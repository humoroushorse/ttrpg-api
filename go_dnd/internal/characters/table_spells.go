package characters

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// TableSpells is what a character can cast, for the tabletop's action lists: the spells it has (its picks but the
// spellbook's, its prepared spells, its feats' and traits'), and those it could prepare (its class's list up to its
// highest slot; the spellbook's under the spellbook rule). The table has checked who may see them.
func (h *CharacterRoutes) TableSpells(ctx context.Context, id uuid.UUID) (tabletop.CharacterSpells, error) {
	q := db.New(h.replica)
	snap, err := LoadSnapshot(ctx, q, id)
	if err != nil {
		return tabletop.CharacterSpells{}, err
	}
	sh := sheet.Compute(snap)
	out := tabletop.CharacterSpells{Level: snap.Level}
	if snap.Class != nil {
		out.Class, out.ClassName, out.Year = snap.Class.Slug, snap.Class.Name, snap.Class.Year
	}
	out.Features, out.Attacks = tableFeatures(snap), tableAttacks(sh)
	if err := tableExtras(ctx, q, id, sh, &out); err != nil {
		return out, err
	}
	inBook := map[string]bool{}
	for _, p := range sh.ChoicePoints {
		if strings.Contains(p.Slot, ":spellbook:") {
			for _, choiceID := range p.ChoiceIDs {
				inBook[choiceID] = true
			}
		}
	}
	choices, err := q.ListChoices(ctx, id)
	if err != nil {
		return out, err
	}
	var book []uuid.UUID
	for _, row := range choices {
		c := row.DndCharacterChoice
		if c.SpellID == nil {
			continue
		}
		// a spellbook's spells are cast once prepared
		if inBook[c.ID.String()] {
			book = append(book, *c.SpellID)
			continue
		}
		out.Yours = append(out.Yours, *c.SpellID)
	}
	prepared, err := q.ListPreparedSpells(ctx, id)
	if err != nil {
		return out, err
	}
	for _, p := range prepared {
		out.Yours = append(out.Yours, p.SpellID)
	}
	out.GrantedFrom, out.GrantedUses = map[string]string{}, map[string]string{}
	for _, g := range sh.Spells {
		key := g.Spell
		switch {
		case g.Spell != "":
			out.GrantedSlugs = append(out.GrantedSlugs, g.Spell)
		case g.Name != "":
			key = strings.ToLower(g.Name)
			out.GrantedNames = append(out.GrantedNames, key)
		default:
			continue
		}
		out.GrantedFrom[key], out.GrantedUses[key] = g.Source, g.Uses
	}
	sc := sh.Spellcasting
	if sc == nil || sc.Change == "level_up" {
		return out, nil
	}
	if sc.SpellbookRule {
		out.Castable, out.Book = book, book
		return out, nil
	}
	highest := sc.PactSlotLevel
	for i, n := range sc.Slots {
		if n > 0 {
			highest = max(highest, i+1)
		}
	}
	class, err := q.CharacterClass(ctx, id)
	if err != nil {
		return out, nil // no class planned: only what it has
	}
	rows, err := q.SpellOptions(ctx)
	if err != nil {
		return out, err
	}
	for _, s := range rows {
		if s.Level >= 1 && int(s.Level) <= highest && slices.Contains(s.ClassIds, class.ID) {
			out.Castable = append(out.Castable, s.ID)
		}
	}
	return out, nil
}

type characterSpells struct {
	CharacterID uuid.UUID             `json:"character_id"`
	Spells      []tabletop.SpellEntry `json:"spells"`
}

// ReadCharacterSpells is GET /characters/{entity_id}/spells: the sheet's Spells card, for whoever may see its sheet.
func (h *CharacterRoutes) ReadCharacterSpells(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() (characterSpells, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return characterSpells{}, err
		}
		if _, err := requireCharacter(ctx, db.New(h.replica), id, userID, access.ViewSheet); err != nil {
			return characterSpells{}, err
		}
		have, err := h.TableSpells(ctx, id)
		if err != nil {
			return characterSpells{}, err
		}
		spells, err := tabletop.SheetSpells(ctx, h.replica, have)
		return characterSpells{CharacterID: id, Spells: spells}, err
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// tableFeatures: the class's and subclass's features up to the character's level, and its species' traits, with
// their text, for the table's action lists.
func tableFeatures(snap sheet.Snapshot) []tabletop.CharacterFeature {
	var out []tabletop.CharacterFeature
	add := func(source string, list []sheet.Feature, upTo int) {
		for _, f := range list {
			if f.Level <= upTo && f.Text != "" {
				out = append(out, tabletop.CharacterFeature{Name: f.Name, Source: source, Text: f.Text})
			}
		}
	}
	if snap.Class != nil {
		add(snap.Class.Name, snap.Class.Features, snap.Level)
	}
	if snap.Subclass != nil {
		add(snap.Subclass.Name, snap.Subclass.Features, snap.Level)
	}
	if snap.Species != nil {
		add(snap.Species.Name, snap.Species.Traits, 20)
	}
	return out
}

// tableAttacks: the sheet's attacks, as the lists show them.
func tableAttacks(sh sheet.Sheet) []tabletop.CharacterAttack {
	out := make([]tabletop.CharacterAttack, 0, len(sh.Attacks))
	for _, a := range sh.Attacks {
		out = append(out, tabletop.CharacterAttack{Key: a.Key, Name: a.Name, Kind: a.Kind, Bonus: a.Bonus.Value, Damage: a.Damage,
			Versatile: a.Versatile, Range: a.Range})
	}
	return out
}
