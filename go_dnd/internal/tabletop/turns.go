package tabletop

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func (c *command) checkFrom(f *fight) error {
	var from int64
	if present, err := c.f.decode("from", &from, false); err != nil || !present {
		return firstErr(err, httpx.Unprocessable("from: field required (the turn_seq you saw)"))
	}
	if f.encounter.TurnSeq == nil || *f.encounter.TurnSeq != from {
		return httpx.Conflict("the turn has moved on since; load the fight again")
	}
	return nil
}

// nextTurnCommand: from round 0 it begins the fight (DMs) and rolls anything not rolled.
func (c *command) nextTurnCommand() ([]Event, error) {
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	if err := c.checkFrom(f); err != nil {
		return nil, err
	}
	dm := c.who.Can(access.RunFights)
	from := f.turn()
	switch {
	case from.Round == 0 && !dm:
		return nil, httpx.Forbidden("only the campaign's DMs begin the fight")
	case from.Round > 0 && !dm:
		i := -1
		if from.CombatantID != nil {
			i = f.index(*from.CombatantID)
		}
		if i < 0 || !c.plays(f.tokens[f.combatants[i].TokenID]) {
			return nil, httpx.Forbidden("it isn't your turn")
		}
	}
	var events []Event
	if from.Round == 0 {
		before := f.slots()
		var rolled []uuid.UUID
		for _, id := range f.ids() {
			i := f.index(id)
			if f.combatants[i].Initiative != nil {
				continue
			}
			if err := c.roll(f, &f.combatants[i], f.tokens[f.combatants[i].TokenID], RollNormal); err != nil {
				return nil, err
			}
			if err := c.writeCombatant(f, i); err != nil {
				return nil, err
			}
			f.place(i)
			rolled = append(rolled, id)
		}
		if len(rolled) > 0 {
			if err := c.saveOrder(f, before); err != nil {
				return nil, err
			}
			e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, rolled, true))
			if err != nil {
				return nil, err
			}
			events = append(events, e)
		}
	}
	to, ok := nextTurn(f.turnSlots(), from)
	if !ok {
		return nil, httpx.Conflict("nobody is in the fight")
	}
	step := turnStep{encounterID: f.encounter.ID, from: from, to: to, inFight: f.inFight}
	ended, concentration, saved, err := c.endDue(step)
	if err != nil {
		return nil, err
	}
	events = append(events, saved...)
	// spells whose time ran out, then those starting to count down (the fight beginning, a caster joining it)
	expired, err := c.expireSpells(f, step)
	if err != nil {
		return nil, err
	}
	started, err := c.startSpellClocks(f, to)
	if err != nil {
		return nil, err
	}
	events = append(append(events, expired...), started...)
	p := turnedPayload{EncounterID: f.encounter.ID, Round: to.Round, CombatantID: to.CombatantID, Sort: to.Sort,
		From:  turnFrom{Round: from.Round, CombatantID: from.CombatantID, Sort: from.Sort, Seq: f.encounter.TurnSeq},
		Ended: ended, Concentration: concentration}
	if i := f.index(*to.CombatantID); f.combatants[i].ReactionUsed {
		f.combatants[i].ReactionUsed = false
		if err := c.writeCombatant(f, i); err != nil {
			return nil, err
		}
		p.ReactionCleared = to.CombatantID
	}
	cleared, wrote, err := c.startTurn(f, f.index(*to.CombatantID))
	if err != nil {
		return nil, err
	}
	p.TurnCleared = cleared
	if wrote {
		e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{*to.CombatantID}, false))
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	// a spell with no duration was for the turn just gone
	gone, err := c.dropTurnAreas()
	if err != nil {
		return nil, err
	}
	events = append(events, gone...)
	turned, err := c.encounterEvent(EncounterTurned, p)
	if err != nil {
		return nil, err
	}
	return append(events, turned), c.setTurn(f, to, &turned.Seq)
}

// deadlinePattern: without a combatant, every deadline of the encounter.
func deadlinePattern(encounterID uuid.UUID, combatantID *uuid.UUID, at string) []byte {
	if combatantID == nil {
		return fmt.Appendf(nil, `[{"deadline": {"encounter_id": %q}}]`, encounterID.String())
	}
	return fmt.Appendf(nil, `[{"deadline": {"encounter_id": %q, "combatant_id": %q, "at": %q}}]`,
		encounterID.String(), combatantID.String(), at)
}

// endDue logs each change with the state before, so health.undo and turn.previous put it back.
func (c *command) endDue(s turnStep) ([]endedEffect, []endedConcentration, []Event, error) {
	var patterns [][]byte
	if s.from.Round > 0 && s.from.CombatantID != nil {
		patterns = append(patterns, deadlinePattern(s.encounterID, s.from.CombatantID, AtEnd))
	}
	if s.to.Round > s.from.Round {
		patterns = append(patterns, deadlinePattern(s.encounterID, nil, ""))
	}
	if s.to.CombatantID != nil {
		patterns = append(patterns, deadlinePattern(s.encounterID, s.to.CombatantID, AtStart))
	}
	seen := map[uuid.UUID]bool{}
	var targets []target
	for _, p := range patterns {
		found, err := c.effectTargets(p)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, t := range found {
			if !seen[t.id()] {
				seen[t.id()] = true
				targets = append(targets, t)
			}
		}
	}
	var ended []endedEffect
	var events []Event
	var casters []uuid.UUID
	for _, t := range targets {
		kept, gone := s.split(t.state.Effects)
		if len(gone) == 0 {
			continue
		}
		after := t.state
		after.Effects = kept
		ev, err := c.save(t, after)
		if err != nil {
			return nil, nil, nil, err
		}
		events = append(events, ev)
		ended = append(ended, endedOf(t, gone)...)
		for _, e := range gone {
			if e.Concentration && e.SourceCharacterID != nil && !slices.Contains(casters, *e.SourceCharacterID) {
				casters = append(casters, *e.SourceCharacterID)
			}
		}
	}
	// the spell is over, so its caster's concentration ends with everything else it held up
	var concentration []endedConcentration
	c.ended = &ended
	defer func() { c.ended = nil }()
	for _, caster := range casters {
		state, err := loadPlayState(c.ctx, c.q, c.scene.CampaignID, caster)
		if err != nil {
			return nil, nil, nil, err
		}
		spells, err := c.endConcentrationSpells(caster, nil)
		if err != nil {
			return nil, nil, nil, err
		}
		held, err := c.endConcentration(caster, "")
		if err != nil {
			return nil, nil, nil, err
		}
		events = append(append(events, spells...), held...)
		ev, err := c.setConcentration(caster, nil)
		if err != nil {
			return nil, nil, nil, err
		}
		if ev != nil {
			events = append(events, *ev)
		}
		if state.ConcentratingOn != nil {
			concentration = append(concentration, endedConcentration{CharacterID: caster, Spell: *state.ConcentratingOn})
		}
	}
	return ended, concentration, events, nil
}

func endedOf(t target, list []Effect) []endedEffect {
	out := make([]endedEffect, len(list))
	for i, e := range list {
		out[i] = endedEffect{Effect: e}
		if t.characterID != nil {
			id := *t.characterID
			out[i].CharacterID = &id
		} else {
			id := t.marker.ID
			out[i].TokenID, out[i].Layer, out[i].ControllerCharacterID = &id, t.marker.Layer, t.marker.ControllerCharacterID
			out[i].SeenBy = t.marker.SeenBy
		}
	}
	return out
}

// previousTurnCommand: when that turn's combatant has left, or its event is past the log's retention,
// it steps back in the order without putting the reaction and effects back.
func (c *command) previousTurnCommand() ([]Event, error) {
	if err := c.who.Require(access.RunFights); err != nil {
		return nil, err
	}
	f, err := c.requireFight()
	if err != nil {
		return nil, err
	}
	if err := c.checkFrom(f); err != nil {
		return nil, err
	}
	now := f.turn()
	if now.Round == 0 {
		return nil, httpx.Conflict("the fight hasn't begun")
	}
	var step turnedPayload
	undo := false
	if seq := f.encounter.TurnSeq; seq != nil {
		row, err := c.q.EventAt(c.ctx, db.EventAtParams{CampaignID: c.scene.CampaignID, Seq: *seq})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return nil, err
		case row.Type == EncounterTurned && json.Unmarshal(row.Payload, &step) == nil &&
			step.EncounterID == f.encounter.ID && step.Undid == nil:
			undo = true
		}
	}
	if undo && step.From.Round == 0 {
		return nil, httpx.Conflict("this is the fight's first turn")
	}
	var to Turn
	if undo && step.From.CombatantID != nil {
		if i := f.index(*step.From.CombatantID); i >= 0 {
			to = turnAt(step.From.Round, *f.slot(i))
		}
	}
	if to.Round == 0 {
		back, ok := previousTurn(f.turnSlots(), now)
		if !ok {
			return nil, httpx.Conflict("this is the fight's first turn")
		}
		to = back
	}
	var events []Event
	p := turnedPayload{EncounterID: f.encounter.ID, Round: to.Round, CombatantID: to.CombatantID, Sort: to.Sort,
		From:  turnFrom{Round: now.Round, CombatantID: now.CombatantID, Sort: now.Sort, Seq: f.encounter.TurnSeq},
		Undid: f.encounter.TurnSeq}
	if undo {
		if id := step.ReactionCleared; id != nil {
			if i := f.index(*id); i >= 0 && !f.combatants[i].ReactionUsed {
				f.combatants[i].ReactionUsed = true
				if err := c.writeCombatant(f, i); err != nil {
					return nil, err
				}
				p.ReactionRestored = id
			}
		}
		if back, err := c.restoreTurn(f, step.TurnCleared); err != nil {
			return nil, err
		} else if back {
			e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{step.TurnCleared.CombatantID}, false))
			if err != nil {
				return nil, err
			}
			events = append(events, e)
		}
		restored, err := c.restoreEffects(step.Ended, step.Concentration)
		if err != nil {
			return nil, err
		}
		events = append(events, restored...)
		p.TurnSeq = step.From.Seq
	}
	turned, err := c.encounterEvent(EncounterTurned, p)
	if err != nil {
		return nil, err
	}
	seq := p.TurnSeq
	if seq == nil {
		seq = &turned.Seq
	}
	return append(events, turned), c.setTurn(f, to, seq)
}

// restoreEffects skips an effect that's back already, and a concentration the caster has replaced.
func (c *command) restoreEffects(ended []endedEffect, concentration []endedConcentration) ([]Event, error) {
	var order []uuid.UUID
	byTarget := map[uuid.UUID][]Effect{}
	targets := map[uuid.UUID]endedEffect{}
	for _, e := range ended {
		id := e.TokenID
		if e.CharacterID != nil {
			id = e.CharacterID
		}
		if id == nil {
			continue
		}
		if _, ok := byTarget[*id]; !ok {
			order = append(order, *id)
			targets[*id] = e
		}
		byTarget[*id] = append(byTarget[*id], e.Effect)
	}
	var events []Event
	for _, id := range order {
		var t target
		var err error
		if ref := targets[id]; ref.CharacterID != nil {
			if !c.viewer.Known[*ref.CharacterID] {
				continue // left the campaign since
			}
			t, err = c.reload(target{characterID: ref.CharacterID})
		} else {
			m, merr := c.q.Token(c.ctx, db.TokenParams{ID: id, CampaignID: c.scene.CampaignID})
			if errors.Is(merr, pgx.ErrNoRows) {
				continue // removed since
			}
			t, err = target{marker: &m, state: markerPlay(m)}, merr
		}
		if err != nil {
			return nil, err
		}
		after := t.state
		after.Effects = slices.Clone(t.state.Effects)
		for _, e := range byTarget[id] {
			if !slices.ContainsFunc(after.Effects, func(x Effect) bool { return x.ID == e.ID }) && len(after.Effects) < maxEffects {
				after.Effects = append(after.Effects, e)
			}
		}
		if len(after.Effects) == len(t.state.Effects) {
			continue
		}
		ev, err := c.save(t, after)
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	for _, conc := range concentration {
		if !c.viewer.Known[conc.CharacterID] {
			continue
		}
		state, err := loadPlayState(c.ctx, c.q, c.scene.CampaignID, conc.CharacterID)
		if err != nil {
			return nil, err
		}
		if state.ConcentratingOn != nil {
			continue
		}
		spell := conc.Spell
		ev, err := c.setConcentration(conc.CharacterID, &spell)
		if err != nil {
			return nil, err
		}
		if ev != nil {
			events = append(events, *ev)
		}
	}
	return events, nil
}
