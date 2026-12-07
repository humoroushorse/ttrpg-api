package characters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
)

// A character's choices: what it picked at each level (species, subclass, feats, skills, spells, ...),
// checked against the catalog and the campaign's rules.

var (
	choiceKinds = []string{"species", "subclass", "background", "feat", "asi", "skill", "expertise", "tool", "language",
		"fighting_style", "equipment_option", "spell", "saving_throw", "resistance", "spellcasting_ability", "option"}
	// kinds that pick a catalog row, and its column
	refKinds = map[string]string{"species": "species", "subclass": "subclass", "background": "background", "feat": "feat", "spell": "spell"}
	// one per character (single class: one subclass)
	singleKinds = []string{"species", "background", "subclass"}
	abilities   = []string{"str", "dex", "con", "int", "wis", "cha"}
	skills      = []string{"acrobatics", "animal_handling", "arcana", "athletics", "deception", "history", "insight", "intimidation",
		"investigation", "medicine", "nature", "perception", "performance", "persuasion", "religion", "sleight_of_hand", "stealth", "survival"}
	refFields = []string{"species_id", "subclass_id", "background_id", "feat_id", "spell_id", "item_id"}
)

type choiceInput struct {
	id        *uuid.UUID
	level     int32
	kind      string
	slot      string
	grantedBy *uuid.UUID
	refs      map[string]*uuid.UUID // species_id, ... -> id
	value     []byte
	override  bool
}

func readChoice(f fields) (choiceInput, error) {
	in := choiceInput{refs: map[string]*uuid.UUID{}}
	if _, err := f.decode("id", &in.id, true); err != nil {
		return in, err
	}
	if present, err := f.decode("level", &in.level, false); err != nil {
		return in, err
	} else if !present {
		return in, httpx.Unprocessable("level: field required")
	}
	if err := checkLevel("level", in.level); err != nil {
		return in, err
	}
	if _, err := f.decode("kind", &in.kind, false); err != nil {
		return in, err
	}
	if !slices.Contains(choiceKinds, in.kind) {
		return in, httpx.Unprocessable("kind must be one of %s", strings.Join(choiceKinds, ", "))
	}
	if _, err := f.decode("slot", &in.slot, false); err != nil {
		return in, err
	}
	if in.slot = strings.TrimSpace(in.slot); in.slot == "" {
		return in, httpx.Unprocessable("slot: field required (the choice point it answers, e.g. class:wizard:skills)")
	}
	if _, err := f.decode("granted_by_id", &in.grantedBy, true); err != nil {
		return in, err
	}
	set := 0
	for _, field := range refFields {
		var id *uuid.UUID
		if _, err := f.decode(field, &id, true); err != nil {
			return in, err
		}
		if id != nil {
			in.refs[field] = id
			set++
		}
	}
	if set > 1 {
		return in, httpx.Unprocessable("a choice picks at most one of %s", strings.Join(refFields, ", "))
	}
	if raw, ok := f["value"]; ok && !isNull(raw) {
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil || v == nil {
			return in, httpx.Unprocessable("value must be an object")
		}
		in.value = raw
	}
	if _, err := f.decode("overrides_filter", &in.override, false); err != nil {
		return in, err
	}
	return in, nil
}

// checkChoice applies the kind's shape and the hard rules (CHARACTER_PLAN.md section 3).
func checkChoice(ctx context.Context, q *db.Queries, st charState, characterID uuid.UUID, in choiceInput, exceptID uuid.UUID) error {
	if col, needsRef := refKinds[in.kind]; needsRef {
		if in.refs[col+"_id"] == nil || len(in.refs) != 1 {
			return httpx.Unprocessable("a %s choice needs %s_id", in.kind, col)
		}
		if err := checkEntry(ctx, q, st, col, *in.refs[col+"_id"], in.override); err != nil {
			return err
		}
	} else if len(in.refs) > 0 && (in.kind != "equipment_option" || in.refs["item_id"] == nil) {
		return httpx.Unprocessable("a %s choice doesn't pick a catalog row (only equipment_option may set item_id)", in.kind)
	}
	if in.kind == "equipment_option" && in.refs["item_id"] != nil {
		if live, err := q.CatalogItemLive(ctx, *in.refs["item_id"]); err != nil {
			return err
		} else if !live {
			return httpx.Unprocessable("item_id: item %s not found", *in.refs["item_id"])
		}
	}
	if in.kind == "species" || in.kind == "background" {
		if in.level != 1 {
			return httpx.Unprocessable("a %s is chosen at level 1", in.kind)
		}
	}
	if in.kind == "spell" && in.grantedBy == nil && !classSpellSlot.MatchString(in.slot) {
		return httpx.Unprocessable("a spell choice is a class's per-level pick (slot class:<class>:cantrips:<level>, " +
			":spells:<level> or :spellbook:<level>) or a feat's or feature's own (with granted_by_id); a class's other spells are prepared")
	}
	if slices.Contains(singleKinds, in.kind) {
		n, err := q.CountChoicesOfKind(ctx, db.CountChoicesOfKindParams{CharacterID: characterID, Kind: in.kind, ExceptID: exceptID})
		if err != nil {
			return err
		}
		if n > 0 {
			return httpx.Conflict("the character already has a %s; replace that choice instead", in.kind)
		}
	}
	if in.grantedBy != nil {
		if *in.grantedBy == exceptID {
			return httpx.Unprocessable("granted_by_id can't be the choice itself")
		}
		if _, err := q.GetChoice(ctx, db.GetChoiceParams{ID: *in.grantedBy, CharacterID: characterID}); errors.Is(err, pgx.ErrNoRows) {
			return httpx.Unprocessable("granted_by_id: choice %s not found on this character", *in.grantedBy)
		} else if err != nil {
			return err
		}
	}
	if err := checkValue(in); err != nil {
		return err
	}
	if in.kind == "subclass" {
		return checkSubclass(ctx, q, characterID, *in.refs["subclass_id"], in.level)
	}
	return nil
}

func checkValue(in choiceInput) error {
	var v map[string]any
	_ = json.Unmarshal(in.value, &v)
	switch in.kind {
	case "asi":
		increases, ok := v["increases"].(map[string]any)
		if !ok || len(increases) == 0 {
			return httpx.Unprocessable(`value: an asi needs {"increases": {"str": 2, ...}}`)
		}
		total := 0.0
		for ability, amount := range increases {
			n, isNumber := amount.(float64)
			if !slices.Contains(abilities, ability) || !isNumber || n < 1 || n > 2 || n != float64(int(n)) {
				return httpx.Unprocessable("value.increases: abilities are %s, each +1 or +2", strings.Join(abilities, ", "))
			}
			total += n
		}
		if total > 3 {
			return httpx.Unprocessable("value.increases: at most +3 in all")
		}
	case "skill", "expertise":
		if skill, _ := v["skill"].(string); !slices.Contains(skills, skill) {
			return httpx.Unprocessable(`value: a %s needs {"skill": one of %s}`, in.kind, strings.Join(skills, ", "))
		}
	case "saving_throw", "spellcasting_ability":
		if ability, _ := v["ability"].(string); !slices.Contains(abilities, ability) {
			return httpx.Unprocessable(`value: a %s needs {"ability": one of %s}`, in.kind, strings.Join(abilities, ", "))
		}
	case "resistance":
		if t, _ := v["damage_type"].(string); strings.TrimSpace(t) == "" {
			return httpx.Unprocessable(`value: a resistance needs {"damage_type": "fire"}`)
		}
	case "option":
		if o, _ := v["option"].(string); strings.TrimSpace(o) == "" {
			return httpx.Unprocessable(`value: an option needs {"option": "..."} (one of the choice point's from)`)
		}
	case "tool", "language", "fighting_style", "equipment_option":
		if len(v) == 0 && len(in.refs) == 0 {
			return httpx.Unprocessable(`value: a %s needs a value ({"%s": "..."})`, in.kind, in.kind)
		}
	}
	return nil
}

// checkSubclass: the subclass belongs to the character's class, a 2014 class can't take a 2024
// subclass, and the subclass is taken at its level (a 2024 class always at 3, even a 2014 subclass).
func checkSubclass(ctx context.Context, q *db.Queries, characterID, subclassID uuid.UUID, level int32) error {
	class, err := q.CharacterClass(ctx, characterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Unprocessable("plan level 1 (the class) before choosing a subclass")
	}
	if err != nil {
		return err
	}
	sub, err := q.SubclassInfo(ctx, subclassID)
	if err != nil {
		return err
	}
	if sub.ParentClassSlug != class.Slug {
		return httpx.Unprocessable("subclass_id: that's a %s subclass, and the character is a %s", sub.ParentClassSlug, class.Slug)
	}
	if class.DndVersionYear == 2014 && sub.DndVersionYear == 2024 {
		return httpx.Unprocessable("subclass_id: a 2014 class can't take a 2024 subclass")
	}
	want := sub.LevelGained
	if class.DndVersionYear == 2024 {
		want = 3
	}
	if level != want {
		return httpx.Unprocessable("level: this subclass is chosen at level %d", want)
	}
	return nil
}

func choiceParams(in choiceInput) (granted, species, subclass, background, feat, spell, item *uuid.UUID) {
	return in.grantedBy, in.refs["species_id"], in.refs["subclass_id"], in.refs["background_id"], in.refs["feat_id"],
		in.refs["spell_id"], in.refs["item_id"]
}

// classSpellSlot is a class's own spell picks (the sheet's choice points): cantrips and learned
// spells at each level, a spellbook's, and cantrips a class feature adds (Divine Order: Thaumaturge).
var classSpellSlot = regexp.MustCompile(`^class:[a-z0-9_-]+:((cantrips|spells|spellbook):([0-9]+|copied)|[a-z0-9-]+:cantrips_known)$`)

var choiceFields = []string{"id", "level", "kind", "slot", "granted_by_id", "species_id", "subclass_id", "background_id",
	"feat_id", "spell_id", "item_id", "value", "overrides_filter"}

// CreateCharacterChoice is POST /characters/{entity_id}/choices.
func (h *CharacterRoutes) CreateCharacterChoice(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.CreateCharacterChoiceParams) {
	f, err := readFields(r, choiceFields...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		in, err := readChoice(f)
		if err != nil {
			return change{}, err
		}
		st, err := loadState(ctx, q, id)
		if err != nil {
			return change{}, err
		}
		if in.id != nil { // a replayed offline create
			if _, err := q.GetChoice(ctx, db.GetChoiceParams{ID: *in.id, CharacterID: id}); err == nil {
				return change{}, nil // already created
			}
		}
		if err := checkChoice(ctx, q, st, id, in, uuid.Nil); err != nil {
			return change{}, err
		}
		g, sp, sc, bg, ft, sl, it := choiceParams(in)
		saved, err := q.InsertChoice(ctx, db.InsertChoiceParams{ID: in.id, CharacterID: id, Level: in.level, Kind: in.kind, Slot: in.slot,
			GrantedByID: g, SpeciesID: sp, SubclassID: sc, BackgroundID: bg, FeatID: ft, SpellID: sl, ItemID: it,
			Value: in.value, OverridesFilter: in.override, UserID: &userID})
		if err != nil {
			return change{}, err
		}
		if isEquipmentSlot(in.slot) {
			if saved.Value, err = grantEquipment(ctx, q, st, id, saved.ID, in.slot, in.value, userID); err != nil {
				return change{}, err
			}
			if err := q.SetChoiceValue(ctx, db.SetChoiceValueParams{Value: saved.Value, ID: saved.ID, CharacterID: id}); err != nil {
				return change{}, err
			}
		}
		return change{action: "choice.add", entity: "character_choice", entityID: &saved.ID, after: toChoice(saved, "")}, nil
	})
}

// ReplaceCharacterChoice is PUT /characters/{entity_id}/choices/{choice_id}: the whole choice. Choices
// it granted stay linked to it, and the sheet flags any that no longer fit.
func (h *CharacterRoutes) ReplaceCharacterChoice(w http.ResponseWriter, r *http.Request, id api.EntityId, choiceID api.ChoiceId, _ api.ReplaceCharacterChoiceParams) {
	f, err := readFields(r, choiceFields...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		existing, err := q.GetChoice(ctx, db.GetChoiceParams{ID: choiceID, CharacterID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.NotFound("Choice %s not found", choiceID)
		}
		if err != nil {
			return change{}, err
		}
		in, err := readChoice(f)
		if err != nil {
			return change{}, err
		}
		st, err := loadState(ctx, q, id)
		if err != nil {
			return change{}, err
		}
		if err := checkChoice(ctx, q, st, id, in, choiceID); err != nil {
			return change{}, err
		}
		// a new equipment package takes back the old one's untouched items and coins; the same one keeps its record
		regrant := false
		if isEquipmentSlot(existing.Slot) || isEquipmentSlot(in.slot) {
			if existing.Slot == in.slot && strings.EqualFold(pickedOption(existing.Value), pickedOption(in.value)) {
				in.value = existing.Value
			} else {
				if err := ungrantEquipment(ctx, q, st, id, existing.Value, userID); err != nil {
					return change{}, err
				}
				regrant = isEquipmentSlot(in.slot)
			}
		}
		g, sp, sc, bg, ft, sl, it := choiceParams(in)
		saved, err := q.UpdateChoice(ctx, db.UpdateChoiceParams{ID: choiceID, CharacterID: id, Level: in.level, Kind: in.kind, Slot: in.slot,
			GrantedByID: g, SpeciesID: sp, SubclassID: sc, BackgroundID: bg, FeatID: ft, SpellID: sl, ItemID: it,
			Value: in.value, OverridesFilter: in.override, UserID: &userID})
		if err != nil {
			return change{}, err
		}
		if regrant {
			if saved.Value, err = grantEquipment(ctx, q, st, id, saved.ID, in.slot, in.value, userID); err != nil {
				return change{}, err
			}
			if err := q.SetChoiceValue(ctx, db.SetChoiceValueParams{Value: saved.Value, ID: saved.ID, CharacterID: id}); err != nil {
				return change{}, err
			}
		}
		return change{action: "choice.update", entity: "character_choice", entityID: &saved.ID,
			before: toChoice(existing, ""), after: toChoice(saved, "")}, nil
	})
}

// DeleteCharacterChoice is DELETE /characters/{entity_id}/choices/{choice_id}. A choice that granted
// other choices (a background's feat) is a 409 until those are removed or re-linked; items it granted
// stay.
func (h *CharacterRoutes) DeleteCharacterChoice(w http.ResponseWriter, r *http.Request, id api.EntityId, choiceID api.ChoiceId, _ api.DeleteCharacterChoiceParams) {
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		existing, err := q.GetChoice(ctx, db.GetChoiceParams{ID: choiceID, CharacterID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.NotFound("Choice %s not found", choiceID)
		}
		if err != nil {
			return change{}, err
		}
		deps, err := q.ChoiceDependents(ctx, choiceID)
		if err != nil {
			return change{}, err
		}
		var blocking []string
		for _, d := range deps {
			if d.Kind == "choice" {
				blocking = append(blocking, d.ID.String())
			}
		}
		if len(blocking) > 0 {
			return change{}, httpx.Conflict("this choice granted %d other choice(s); remove or re-link them first: %s",
				len(blocking), strings.Join(blocking, ", "))
		}
		if isEquipmentSlot(existing.Slot) {
			st, err := loadState(ctx, q, id)
			if err != nil {
				return change{}, err
			}
			if err := ungrantEquipment(ctx, q, st, id, existing.Value, userID); err != nil {
				return change{}, err
			}
		}
		if err := q.DeleteChoice(ctx, db.DeleteChoiceParams{ID: choiceID, CharacterID: id}); err != nil {
			return change{}, err
		}
		return change{action: "choice.remove", entity: "character_choice", entityID: &existing.ID, before: toChoice(existing, "")}, nil
	})
}
