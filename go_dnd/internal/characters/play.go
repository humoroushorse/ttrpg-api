package characters

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
	"github.com/humoroushorse/go_dnd/pkg/logging"
)

// playSnapshot is the character's snapshot with what's on it as it plays (sheet.Play), so the sheet lists its
// effects' rows: for the sheet page, the table's numbers and its rolls. play reads the effects (the primary for a
// roll, so an effect added a moment ago counts); dm: the viewer is a DM, who sees DM-only effects and may skip what
// hurts.
func (h *CharacterRoutes) playSnapshot(ctx context.Context, play *db.Queries, id uuid.UUID, dm bool) (
	sheet.Snapshot, error) {
	snap, err := LoadSnapshot(ctx, db.New(h.replica), id)
	if err != nil {
		return snap, err
	}
	snap.Play, err = h.loadPlay(ctx, play, id, snap.Edition, dm)
	return snap, err
}

// loadPlay reads the character's effects, exhaustion, its effects' spells' atoms, the edition's conditions' atoms,
// and what its givers give.
func (h *CharacterRoutes) loadPlay(ctx context.Context, q *db.Queries, characterID uuid.UUID, edition int, dm bool) (
	*sheet.Play, error) {
	out := &sheet.Play{DM: dm}
	row, err := q.CharacterPlayEffects(ctx, characterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Exhaustion = int(row.Exhaustion)
	var effects []tabletop.Effect
	if err := json.Unmarshal(row.Effects, &effects); err != nil {
		return nil, err
	}
	// one only the DMs see stays theirs: it doesn't show for a player
	effects = slices.DeleteFunc(effects, func(e tabletop.Effect) bool { return e.Visibility == tabletop.VisibleDMs && !dm })
	spells, err := h.spellAtoms(ctx, q, effects)
	if err != nil {
		return nil, err
	}
	if out.Exhaustion > 0 || slices.ContainsFunc(effects, func(e tabletop.Effect) bool { return e.Kind == tabletop.EffectCondition }) {
		if out.Conditions, err = conditionAtoms(ctx, q, edition); err != nil {
			return nil, err
		}
	}
	given := givenFor(ctx, characterID, effects, h.givenBy)
	for _, e := range effects {
		pe := sheet.PlayEffect{ID: e.ID, Name: e.Name, SpellID: e.SpellID, Choice: e.Choice}
		switch {
		case e.Kind == tabletop.EffectCondition:
			pe.Condition = e.Condition
		case e.SpellID != nil:
			pe.Atoms = spells[*e.SpellID]
		default:
			pe.Given = given[e.ID]
		}
		out.Effects = append(out.Effects, pe)
	}
	return out, nil
}

// givenFor is what each effect from another character gives (its feature's die, by the effect's name), by effect.
// A giver whose sheet won't load (deleted, broken) gives nothing; the roll goes on without it.
func givenFor(ctx context.Context, characterID uuid.UUID, effects []tabletop.Effect,
	givenBy func(context.Context, uuid.UUID) ([]sheet.GivenBonus, error)) map[uuid.UUID][]sheet.GivenBonus {
	out := map[uuid.UUID][]sheet.GivenBonus{}
	gives := map[uuid.UUID][]sheet.GivenBonus{}
	for _, e := range effects {
		if e.Kind == tabletop.EffectCondition || e.SpellID != nil || e.SourceCharacterID == nil ||
			*e.SourceCharacterID == characterID {
			continue
		}
		giver := *e.SourceCharacterID
		list, ok := gives[giver]
		if !ok {
			var err error
			if list, err = givenBy(ctx, giver); err != nil {
				logging.FromContext(ctx).Warn("roll situation: the giver's sheet didn't load",
					"giver_id", giver, "effect", e.Name, "error", err)
				list = nil
			}
			gives[giver] = list
		}
		for _, g := range list {
			if strings.EqualFold(g.Feature, e.Name) {
				out[e.ID] = append(out[e.ID], g)
			}
		}
	}
	return out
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

// conditionAtoms are the edition's condition atoms, by the table's condition code (poisoned, exhaustion).
func conditionAtoms(ctx context.Context, q *db.Queries, edition int) (map[string][]sheet.Effect, error) {
	if edition == 0 {
		edition = 2024
	}
	rows, err := q.ConditionEffects(ctx, int32(edition))
	if err != nil {
		return nil, err
	}
	out := map[string][]sheet.Effect{}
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
