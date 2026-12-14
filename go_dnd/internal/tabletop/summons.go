package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Summons from spells (docs/vtt/lld-dnd.md, "Spells tab and cast areas"): what a spell's summon effects allow, read
// from its VTT block (vtt_spell.v1.schema.json, Summon), for the Summons list and for summon.place's check. Only
// effects that add creatures count: a transform (Polymorph) or a target (Simulacrum) comes later.

// The most of one option a summon puts down, when the spell's count depends on its caster.
const maxSummonCount = 20

// varAmount is the VTT block's VarAmount: base + var × times.
type varAmount struct {
	Base  float64 `json:"base"`
	Var   *string `json:"var"`
	Times float64 `json:"times"`
}

// value: the amount at the spell's own level; false when it depends on something of its caster's.
func (a varAmount) value(spellLevel int) (float64, bool) {
	if a.Var == nil {
		return a.Base, true
	}
	if *a.Var == "__CAST_LEVEL" {
		return a.Base + float64(spellLevel)*a.Times, true
	}
	return a.Base, false
}

type summonQuery struct {
	CreatureTypes    []string   `json:"creature_types"`
	CreatureSubtypes []string   `json:"creature_subtypes"`
	CrMax            *varAmount `json:"cr_max"`
	CrMaxFraction    *string    `json:"cr_max_fraction"`
	SizeMax          *string    `json:"size_max"`
}

type summonOption struct {
	From       string       `json:"from"`
	StatBlocks []string     `json:"stat_blocks"`
	Query      *summonQuery `json:"query"`
	Count      *varAmount   `json:"count"`
	UpTo       bool         `json:"up_to"`
}

type controlEnd struct {
	On      string `json:"on"`
	Timing  string `json:"timing"`
	Ability string `json:"ability"`
}

type spellSummon struct {
	Effect      string         `json:"effect"`
	Options     []summonOption `json:"options"`
	Control     string         `json:"control"`
	ControlEnds []controlEnd   `json:"control_ends"`
}

// SummonCreature is a catalog monster a summon allows.
type SummonCreature struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	Slug            string    `json:"slug"`
	SourceSlug      string    `json:"source_slug"`
	Size            []string  `json:"size"`
	CreatureType    string    `json:"creature_type"`
	ChallengeRating *string   `json:"challenge_rating"`
	IsSrd           bool      `json:"is_srd"`
}

// SummonOptionView is one way to fill a spell's summon (Conjure Animals' "8 beasts of CR 1/4 or lower").
type SummonOptionView struct {
	// its place among the spell's summon options, which summon.place names
	Index int    `json:"index"`
	Label string `json:"label"`
	Count int    `json:"count"`
	UpTo  bool   `json:"up_to"`
	// obeys_you, friendly or uncontrolled
	Control string `json:"control"`
	// how control can end ("a Charisma save at the end of each of its turns"); null: it doesn't
	ControlNote *string          `json:"control_note"`
	Creatures   []SummonCreature `json:"creatures"`
}

// SpellSummonsView is GET .../spells/{spell_id}/summons's answer.
type SpellSummonsView struct {
	SpellID    uuid.UUID          `json:"spell_id"`
	Name       string             `json:"name"`
	Slug       string             `json:"slug"`
	SourceSlug string             `json:"source_slug"`
	Level      int32              `json:"level"`
	Options    []SummonOptionView `json:"options"`
}

var sizeIndex = map[string]int32{"tiny": 1, "small": 2, "medium": 3, "large": 4, "huge": 5, "gargantuan": 6}

var abilityNames = map[string]string{"str": "Strength", "dex": "Dexterity", "con": "Constitution", "int": "Intelligence",
	"wis": "Wisdom", "cha": "Charisma"}

var crFractions = map[string]float64{"0": 0, "1/8": 0.125, "1/4": 0.25, "1/2": 0.5}

// spellSummonsOf reads what the spell can summon, the creatures each option allows in its edition.
func spellSummonsOf(ctx context.Context, q *db.Queries, spellID uuid.UUID) (SpellSummonsView, error) {
	spell, err := q.SpellToSummon(ctx, spellID)
	if errors.Is(err, pgx.ErrNoRows) {
		return SpellSummonsView{}, httpx.NotFound("Spell %s not found", spellID)
	}
	if err != nil {
		return SpellSummonsView{}, err
	}
	var block struct {
		Modes []struct {
			Summons []spellSummon `json:"summons"`
		} `json:"modes"`
	}
	if err := json.Unmarshal(spell.Vtt, &block); err != nil {
		return SpellSummonsView{}, err
	}
	out := SpellSummonsView{SpellID: spell.ID, Name: spell.Name, Slug: spell.Slug, SourceSlug: spell.SourceSlug,
		Level: spell.Level, Options: []SummonOptionView{}}
	for _, mode := range block.Modes {
		for _, summon := range mode.Summons {
			if summon.Effect != "" && summon.Effect != "summon" {
				continue
			}
			for _, option := range summon.Options {
				if option.From != "stat_blocks" && option.From != "query" {
					continue
				}
				view, err := summonOptionView(ctx, q, summon, option, int(spell.Level), spell.DndVersionYear)
				if err != nil {
					return SpellSummonsView{}, err
				}
				view.Index = len(out.Options)
				out.Options = append(out.Options, view)
			}
		}
	}
	return out, nil
}

func summonOptionView(ctx context.Context, q *db.Queries, summon spellSummon, option summonOption, level int,
	year int32) (SummonOptionView, error) {
	count, upTo := 1, option.UpTo
	if option.Count != nil {
		amount, known := option.Count.value(level)
		count = int(math.Max(math.Round(amount), 1))
		if !known {
			count, upTo = maxSummonCount, true
		}
	}
	count = min(count, maxSummonCount)
	control := summon.Control
	if control == "" {
		control = "obeys_you"
	}
	view := SummonOptionView{Count: count, UpTo: upTo, Control: control, ControlNote: controlNote(summon.ControlEnds),
		Creatures: []SummonCreature{}}
	var err error
	var crMax *float64
	if option.From == "stat_blocks" {
		view.Creatures, err = summonBySlug(ctx, q, year, option.StatBlocks)
	} else {
		crMax, view.Creatures, err = summonByQuery(ctx, q, year, option.Query, level)
	}
	view.Label = summonLabel(option, view, crMax)
	return view, err
}

func summonBySlug(ctx context.Context, q *db.Queries, year int32, slugs []string) ([]SummonCreature, error) {
	rows, err := q.SummonMonstersBySlug(ctx, db.SummonMonstersBySlugParams{Year: year, Slugs: slugs})
	out := make([]SummonCreature, len(rows))
	for i, r := range rows {
		out[i] = SummonCreature{ID: r.ID, Name: r.Name, Slug: r.Slug, SourceSlug: r.SourceSlug, Size: r.Size,
			CreatureType: r.CreatureType, ChallengeRating: r.ChallengeRating, IsSrd: r.IsSrd}
	}
	return out, err
}

// summonByQuery: the monsters a query allows, and its challenge rating limit (nil: none).
func summonByQuery(ctx context.Context, q *db.Queries, year int32, query *summonQuery, level int) (*float64, []SummonCreature, error) {
	params := db.SummonMonstersByQueryParams{Year: year, CreatureTypes: []string{}, CreatureSubtypes: []string{}}
	var crMax *float64
	if query != nil {
		params.CreatureTypes = lowered(query.CreatureTypes)
		params.CreatureSubtypes = lowered(query.CreatureSubtypes)
		if query.CrMaxFraction != nil {
			if cr, ok := crFractions[*query.CrMaxFraction]; ok {
				crMax = &cr
			}
		} else if query.CrMax != nil {
			if cr, known := query.CrMax.value(level); known {
				crMax = &cr
			}
		}
		if query.SizeMax != nil {
			if index, ok := sizeIndex[strings.ToLower(*query.SizeMax)]; ok {
				params.SizeMax = &index
			}
		}
	}
	params.CrMax = crMax
	rows, err := q.SummonMonstersByQuery(ctx, params)
	out := make([]SummonCreature, len(rows))
	for i, r := range rows {
		out[i] = SummonCreature{ID: r.ID, Name: r.Name, Slug: r.Slug, SourceSlug: r.SourceSlug, Size: r.Size,
			CreatureType: r.CreatureType, ChallengeRating: r.ChallengeRating, IsSrd: r.IsSrd}
	}
	return crMax, out, err
}

func lowered(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = strings.ToLower(w)
	}
	return out
}

// summonLabel: "Bestial Spirit", "Skeleton or Zombie", "up to 3 Ghouls", "3 of 15 kinds", "8 beasts of CR 1/4 or
// lower", "1 demon of CR 5 or lower"
func summonLabel(option summonOption, view SummonOptionView, crMax *float64) string {
	prefix := ""
	if view.UpTo {
		prefix = "up to "
	}
	one := view.Count == 1 && !view.UpTo
	if option.From == "stat_blocks" {
		if len(view.Creatures) > namedKinds {
			return fmt.Sprintf("%s%d of %d kinds", prefix, view.Count, len(view.Creatures))
		}
		names := make([]string, len(view.Creatures))
		for i, creature := range view.Creatures {
			names[i] = creature.Name
			if !one {
				names[i] = plural(creature.Name)
			}
		}
		if one {
			return strings.Join(names, " or ")
		}
		return fmt.Sprintf("%s%d %s", prefix, view.Count, strings.Join(names, " or "))
	}
	kinds := []string{"creature"}
	if option.Query != nil && len(option.Query.CreatureSubtypes) > 0 {
		kinds = lowered(option.Query.CreatureSubtypes)
	} else if option.Query != nil && len(option.Query.CreatureTypes) > 0 {
		kinds = lowered(option.Query.CreatureTypes)
	}
	if !one {
		for i, kind := range kinds {
			kinds[i] = plural(kind)
		}
	}
	label := fmt.Sprintf("%s%d %s", prefix, view.Count, strings.Join(kinds, " or "))
	if crMax != nil {
		label += fmt.Sprintf(" of CR %s or lower", crText(*crMax))
	}
	if option.Query != nil && option.Query.SizeMax != nil {
		label += fmt.Sprintf(", %s or smaller", strings.ToLower(*option.Query.SizeMax))
	}
	return label
}

// A spell's stat blocks are named in its label up to this many; past it, counted.
const namedKinds = 3

// Words the same in the plural; names already plural (Manes) end in s and stay too.
var samePlural = map[string]bool{"fey": true, "undead": true, "sheep": true, "deer": true}

// plural: a creature's name or kind in the plural, by its last word ("Giant Wolf Spider" → "Giant Wolf Spiders",
// "Dretch" → "Dretches", "monstrosity" → "monstrosities"). Enough for the catalog's names, not every English noun.
func plural(name string) string {
	word := strings.ToLower(name[strings.LastIndex(name, " ")+1:])
	switch {
	case word == "" || samePlural[word] || strings.HasSuffix(word, "s"):
		return name
	case strings.HasSuffix(word, "wolf"), strings.HasSuffix(word, "elf"), strings.HasSuffix(word, "dwarf"):
		return name[:len(name)-1] + "ves"
	case strings.HasSuffix(word, "y") && len(word) > 1 && !strings.ContainsRune("aeiou", rune(word[len(word)-2])):
		return name[:len(name)-1] + "ies"
	case strings.HasSuffix(word, "x"), strings.HasSuffix(word, "ch"), strings.HasSuffix(word, "sh"):
		return name + "es"
	}
	return name + "s"
}

func crText(cr float64) string {
	for text, value := range crFractions {
		if value == cr && text != "0" {
			return text
		}
	}
	return fmt.Sprintf("%g", cr)
}

// controlNote: how the caster can lose it ("a Charisma save at the end of each of its turns"); the spell ending is
// left out, as every summon ends with its spell.
func controlNote(ends []controlEnd) *string {
	var notes []string
	for _, end := range ends {
		if end.On != "save" {
			continue
		}
		save := "a save"
		if ability := abilityNames[end.Ability]; ability != "" {
			save = "a " + ability + " save"
		}
		when := ""
		switch end.Timing {
		case "end_of_turn":
			when = " at the end of each of its turns"
		case "start_of_turn":
			when = " at the start of each of its turns"
		}
		notes = append(notes, save+when)
	}
	if len(notes) == 0 {
		return nil
	}
	note := strings.Join(notes, "; ")
	return &note
}

// ListVttSpellSummons is GET /vtt/campaigns/{entity_id}/spells/{spell_id}/summons: what the spell can summon, for
// the Summons list (members).
func (h *TableRoutes) ListVttSpellSummons(w http.ResponseWriter, r *http.Request, id api.EntityId, spellID uuid.UUID) {
	ctx := r.Context()
	out, err := func() (SpellSummonsView, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return SpellSummonsView{}, err
		}
		q := db.New(h.replica)
		if _, err := require(ctx, q, id, userID, access.ViewTable); err != nil {
			return SpellSummonsView{}, err
		}
		return spellSummonsOf(ctx, q, spellID)
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
