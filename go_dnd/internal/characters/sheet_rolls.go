package characters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
	"github.com/humoroushorse/go_dnd/pkg/logging"
)

// BuildRoll is a character's roll from its sheet at its current level and what's on it in the campaign (its
// effects' spells, its conditions, its exhaustion, a die another character gave it), for the log's sheet rolls (the
// table's and the sheet page's). The caller has checked who may roll it (playlog.RollFromSheet).
func (h *CharacterRoutes) BuildRoll(ctx context.Context, campaignID, id uuid.UUID, r sheetroll.Request) (
	sheetroll.Built, error) {
	snap, err := LoadSnapshot(ctx, db.New(h.replica), id)
	if err != nil {
		return sheetroll.Built{}, err
	}
	sit, err := h.situation(ctx, campaignID, id, r.DM)
	if err != nil {
		return sheetroll.Built{}, err
	}
	return sheetroll.Build(sheet.Compute(snap), r, sit)
}

// situation reads what's on the character from the primary (an effect added a moment ago counts): its Always on
// switches, its campaign effects, conditions and exhaustion.
func (h *CharacterRoutes) situation(ctx context.Context, campaignID, characterID uuid.UUID, dm bool) (
	sheetroll.Situation, error) {
	q := db.New(h.master)
	var sit sheetroll.Situation
	var effects []tabletop.Effect
	row, err := q.GetCharacter(ctx, characterID)
	if err != nil {
		return sit, err
	}
	ruleSet, _, err := effectiveRules(ctx, q, row.DndCharacter, campaignID)
	if err != nil {
		return sit, err
	}
	sit.Edition = ruleSet.Edition
	alwaysOn, err := q.ListAlwaysOn(ctx, characterID)
	if err != nil {
		return sit, err
	}
	for _, r := range alwaysOn {
		var atoms []sheet.Effect
		if err := json.Unmarshal(r.Effects, &atoms); err != nil {
			return sit, err
		}
		for _, a := range atoms {
			if b, ok := alwaysOnBonus(r.SpellID, r.Name, a); ok {
				sit.Bonuses = append(sit.Bonuses, b)
			}
		}
	}
	play, err := q.CharacterPlayEffects(ctx, characterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return sit, nil
	}
	if err != nil {
		return sit, err
	}
	sit.Exhaustion = int(play.Exhaustion)
	if err := json.Unmarshal(play.Effects, &effects); err != nil {
		return sit, err
	}
	// one only the DMs see stays theirs: it doesn't show in a player's roll
	effects = slices.DeleteFunc(effects, func(e tabletop.Effect) bool { return e.Visibility == tabletop.VisibleDMs && !dm })
	spells, err := h.spellAtoms(ctx, q, effects)
	if err != nil {
		return sit, err
	}
	conditions, err := h.conditionAtoms(ctx, q, effects, sit.Edition)
	if err != nil {
		return sit, err
	}
	bonuses, modes := effectsSituation(ctx, characterID, effects, spells, conditions, h.givenBy)
	sit.Bonuses, sit.Modes = append(sit.Bonuses, bonuses...), modes
	return sit, nil
}

// effectsSituation is what the character's campaign effects add to its rolls: its spells' bonuses, its conditions'
// modes, and dice other characters gave it (givenBy reads what a giver gives).
func effectsSituation(ctx context.Context, characterID uuid.UUID, effects []tabletop.Effect,
	spells map[uuid.UUID][]sheet.Effect, conditions map[string][]sheet.Effect,
	givenBy func(context.Context, uuid.UUID) ([]sheet.GivenBonus, error)) ([]sheetroll.Bonus, []sheetroll.ModeSource) {
	var bonuses []sheetroll.Bonus
	var modes []sheetroll.ModeSource
	given := map[uuid.UUID][]sheet.GivenBonus{}
	// the same spell from two casters doesn't stack: the first one counts
	spellSeen := map[uuid.UUID]bool{}
	for _, e := range effects {
		if e.SpellID != nil {
			if spellSeen[*e.SpellID] {
				continue
			}
			spellSeen[*e.SpellID] = true
		}
		switch {
		case e.Kind == tabletop.EffectCondition:
			for _, a := range conditions[e.Condition] {
				if a.Type == "roll_modifier" && a.Condition == "" {
					modes = append(modes, sheetroll.ModeSource{Key: "condition:" + e.Condition, Label: e.Name,
						Mode: a.Mod, On: rollTargets(a.On), Offered: a.Apply == sheetroll.ApplyOffered,
						Situational: a.Situational})
				}
			}
		case e.SpellID != nil:
			for _, a := range spells[*e.SpellID] {
				if b, ok := effectBonus(e, a); ok {
					bonuses = append(bonuses, b)
				}
			}
		case e.SourceCharacterID != nil && *e.SourceCharacterID != characterID:
			gives, ok := given[*e.SourceCharacterID]
			if !ok {
				// a giver whose sheet won't load (deleted, broken) gives nothing; the roll goes on without it
				var err error
				if gives, err = givenBy(ctx, *e.SourceCharacterID); err != nil {
					logging.FromContext(ctx).Warn("roll situation: the giver's sheet didn't load",
						"giver_id", *e.SourceCharacterID, "effect", e.Name, "error", err)
					gives = nil
				}
				given[*e.SourceCharacterID] = gives
			}
			for _, g := range gives {
				if strings.EqualFold(g.Feature, e.Name) {
					bonuses = append(bonuses, givenBonus(e, g))
				}
			}
		}
	}
	return bonuses, modes
}

// spellAtoms are the effect atoms of the effects' spells, by spell.
func (h *CharacterRoutes) spellAtoms(ctx context.Context, q *db.Queries, effects []tabletop.Effect) (
	map[uuid.UUID][]sheet.Effect, error) {
	var ids []uuid.UUID
	for _, e := range effects {
		if e.SpellID != nil && !slices.Contains(ids, *e.SpellID) {
			ids = append(ids, *e.SpellID)
		}
	}
	out := map[uuid.UUID][]sheet.Effect{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.SpellEffects(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		var atoms []sheet.Effect
		if err := json.Unmarshal(r.Effects, &atoms); err != nil {
			return nil, err
		}
		out[r.ID] = atoms
	}
	return out, nil
}

// conditionAtoms are the edition's condition atoms, by the table's condition code (poisoned).
func (h *CharacterRoutes) conditionAtoms(ctx context.Context, q *db.Queries, effects []tabletop.Effect, edition int) (
	map[string][]sheet.Effect, error) {
	out := map[string][]sheet.Effect{}
	if !slices.ContainsFunc(effects, func(e tabletop.Effect) bool { return e.Kind == tabletop.EffectCondition }) {
		return out, nil
	}
	rows, err := q.ConditionEffects(ctx, int32(edition))
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		var atoms []sheet.Effect
		if err := json.Unmarshal(r.Effects, &atoms); err != nil {
			return nil, err
		}
		out[strings.TrimPrefix(r.Slug, "condition:")] = atoms
	}
	return out, nil
}

// givenBy is what a character gives others to roll (Bardic Inspiration), at its current level.
func (h *CharacterRoutes) givenBy(ctx context.Context, characterID uuid.UUID) ([]sheet.GivenBonus, error) {
	snap, err := LoadSnapshot(ctx, db.New(h.replica), characterID)
	if err != nil {
		return nil, err
	}
	return sheet.Compute(snap).Gives, nil
}

// effectBonus is a spell effect's roll_bonus atom as the roll's bonus. An atom that asks the caster to pick a skill
// (Guidance 2024) applies to that skill's checks; with none picked, it's offered on any check.
func effectBonus(e tabletop.Effect, a sheet.Effect) (sheetroll.Bonus, bool) {
	if a.Type != "roll_bonus" || (a.Die == "" && a.Amount == nil) {
		return sheetroll.Bonus{}, false
	}
	b := sheetroll.Bonus{Key: "effect:" + e.ID.String(), Label: e.Name, Die: a.Die, On: rollTargets(a.On),
		Apply: a.Apply, Once: a.Limit == "once", EffectID: &e.ID}
	if a.Amount != nil {
		b.Amount = *a.Amount
	}
	if b.Apply == "" {
		b.Apply = sheetroll.ApplyAlways
	}
	if a.Kind == "skill" && a.Choice != nil {
		if e.Choice != "" {
			b.On = []string{"ability_check:" + e.Choice}
		} else {
			b.Apply = sheetroll.ApplyOffered
		}
	}
	return b, true
}

// givenBonus is a die another character gave this one (an effect named after its feature, from it).
func givenBonus(e tabletop.Effect, g sheet.GivenBonus) sheetroll.Bonus {
	apply := g.Apply
	if apply == "" {
		apply = sheetroll.ApplyOffered
	}
	return sheetroll.Bonus{Key: "effect:" + e.ID.String(), Label: e.Name, Die: g.Die, On: rollTargets(g.On),
		Apply: apply, Once: g.Limit == "once", EffectID: &e.ID}
}

// alwaysOnBonus is an Always on spell's roll_bonus atom as the roll's bonus: on every roll it fits, never spent,
// and a skill pick (Guidance 2024) left out, so it adds to every check.
func alwaysOnBonus(spellID uuid.UUID, name string, a sheet.Effect) (sheetroll.Bonus, bool) {
	if a.Type != "roll_bonus" || (a.Die == "" && a.Amount == nil) {
		return sheetroll.Bonus{}, false
	}
	b := sheetroll.Bonus{Key: "always:" + spellID.String(), Label: name, Die: a.Die, On: rollTargets(a.On),
		Apply: sheetroll.ApplyAlways, Kept: true}
	if a.Amount != nil {
		b.Amount = *a.Amount
	}
	return b, true
}

// alwaysOnSwitch is one of the character's Always on switches: an at-will cantrip it has that changes rolls or
// attacks (Guidance, True Strike), and whether it's on.
type alwaysOnSwitch struct {
	SpellID uuid.UUID `json:"spell_id"`
	Name    string    `json:"name"`
	On      bool      `json:"on"`
}

// alwaysOnAtoms are the effect atoms an Always on switch is for.
var alwaysOnAtoms = []string{"roll_bonus", "attack_variant"}

// alwaysOnSwitches is the character's cantrips (its picks and prepared, its feats' and traits') with an atom Always on
// is for, each on or not. A switch left on for a cantrip it no longer has is listed too, so it can be switched off.
func (h *CharacterRoutes) alwaysOnSwitches(ctx context.Context, q *db.Queries, characterID uuid.UUID) (
	[]alwaysOnSwitch, error) {
	have, err := h.TableSpells(ctx, characterID)
	if err != nil {
		return nil, err
	}
	year := have.Year
	if year == 0 {
		year = 2024
	}
	rows, err := q.CantripEffects(ctx, db.CantripEffectsParams{Ids: nonNil(have.Yours), Year: int32(year),
		Slugs: nonNil(have.GrantedSlugs), Names: nonNil(have.GrantedNames)})
	if err != nil {
		return nil, err
	}
	on, err := q.ListAlwaysOn(ctx, characterID)
	if err != nil {
		return nil, err
	}
	isOn := func(id uuid.UUID) bool {
		return slices.ContainsFunc(on, func(r db.ListAlwaysOnRow) bool { return r.SpellID == id })
	}
	out := []alwaysOnSwitch{}
	listed := func(id uuid.UUID) bool {
		return slices.ContainsFunc(out, func(s alwaysOnSwitch) bool { return s.SpellID == id })
	}
	for _, r := range rows {
		var atoms []sheet.Effect
		if err := json.Unmarshal(r.Effects, &atoms); err != nil {
			return nil, err
		}
		if !listed(r.ID) && slices.ContainsFunc(atoms, func(a sheet.Effect) bool { return slices.Contains(alwaysOnAtoms, a.Type) }) {
			out = append(out, alwaysOnSwitch{SpellID: r.ID, Name: r.Name, On: isOn(r.ID)})
		}
	}
	for _, r := range on {
		if !listed(r.SpellID) {
			out = append(out, alwaysOnSwitch{SpellID: r.SpellID, Name: r.Name, On: true})
		}
	}
	return out, nil
}

func nonNil[T any](list []T) []T {
	if list == nil {
		return []T{}
	}
	return list
}

// rollTargets reads atoms written before the ETL named attack rolls "attack".
func rollTargets(on []string) []string {
	out := make([]string, len(on))
	for i, t := range on {
		if t == "attack_roll" {
			t = "attack"
		}
		out[i] = t
	}
	return out
}

// bonusView and modeView are the situation as the strip shows it: whether each hurts, and whether the caller may
// leave it off a roll.
type bonusView struct {
	sheetroll.Bonus
	Harmful   bool `json:"harmful"`
	Skippable bool `json:"skippable"`
}

type modeView struct {
	sheetroll.ModeSource
	Harmful   bool `json:"harmful"`
	Skippable bool `json:"skippable"`
}

// GetRollSituation is GET /campaigns/{entity_id}/characters/{character_id}/roll-situation: what changes the
// character's sheet rolls as it stands (its effects' bonuses, its conditions, its exhaustion), with the keys a roll's
// use and skip name. Whoever may see its sheet; an effect only the DMs see is in a DM's only.
func (h *CharacterRoutes) GetRollSituation(w http.ResponseWriter, r *http.Request, id api.EntityId,
	characterID api.CharacterId) {
	ctx := r.Context()
	out, err := func() (map[string]any, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return nil, err
		}
		who, err := requireCharacter(ctx, db.New(h.replica), characterID, userID, access.ViewSheet)
		if err != nil {
			return nil, err
		}
		if who.CampaignID == nil || *who.CampaignID != id {
			return nil, notFound(characterID)
		}
		return h.rollSituationView(ctx, id, characterID, who.Campaign.Role == access.DM)
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// GetCharacterRollSituation is GET /characters/{entity_id}/roll-situation: the roll situation in the character's
// campaign, or with none its own.
func (h *CharacterRoutes) GetCharacterRollSituation(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() (map[string]any, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return nil, err
		}
		who, err := requireCharacter(ctx, db.New(h.replica), id, userID, access.ViewSheet)
		if err != nil {
			return nil, err
		}
		campaignID := uuid.Nil
		if who.CampaignID != nil {
			campaignID = *who.CampaignID
		}
		return h.rollSituationView(ctx, campaignID, id, who.CampaignID != nil && who.Campaign.Role == access.DM)
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// rollSituationView is the situation as the strip shows it (RollSituation); campaignID uuid.Nil: no campaign.
func (h *CharacterRoutes) rollSituationView(ctx context.Context, campaignID, characterID uuid.UUID, dm bool) (
	map[string]any, error) {
	sit, err := h.situation(ctx, campaignID, characterID, dm)
	if err != nil {
		return nil, err
	}
	switches, err := h.alwaysOnSwitches(ctx, db.New(h.replica), characterID)
	if err != nil {
		return nil, err
	}
	bonuses := make([]bonusView, len(sit.Bonuses))
	for i, b := range sit.Bonuses {
		bonuses[i] = bonusView{Bonus: b, Harmful: b.Harmful(), Skippable: b.Skippable(dm)}
	}
	modes := make([]modeView, len(sit.Modes))
	for i, m := range sit.Modes {
		modes[i] = modeView{ModeSource: m, Harmful: m.Harmful(), Skippable: m.Skippable(dm)}
	}
	return map[string]any{"bonuses": bonuses, "modes": modes, "exhaustion": sit.Exhaustion,
		"edition": sit.Edition, "exhaustion_skippable": dm, "always_on": switches}, nil
}
