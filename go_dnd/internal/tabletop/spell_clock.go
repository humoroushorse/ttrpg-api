package tabletop

import (
	"encoding/json"

	"github.com/google/uuid"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Active spells' durations (docs/vtt/lld-dnd.md, "Casting from the sheet and active spells"). In a fight a spell of
// its caster counts down as an effect does, to the start of the caster's turn (clock.go), from the rounds it had left
// or its whole duration; durations in rounds and minutes count, longer ones stay labels. When the fight ends it keeps
// the rounds it has left, and nothing counts down until the next. A rest ends those with no more time left than it
// takes: a short rest an hour's, a long rest 8 hours'. Going back a turn doesn't bring an expired spell back.

// EndedByTime is why a spell ended when its time ran out, in a fight or with a rest.
const EndedByTime = "expired"

// restMinutes: what a rest takes, so what a spell with no more time than that doesn't outlast.
var restMinutes = map[string]int{RestShort: 60, RestLong: 8 * 60}

func spellDeadline(row db.DndVttActiveSpellView) *Deadline {
	if len(row.Deadline) == 0 {
		return nil
	}
	var d Deadline
	if json.Unmarshal(row.Deadline, &d) != nil {
		return nil
	}
	return &d
}

func spellDuration(row db.DndVttActiveSpellView) *Duration {
	if len(row.Duration) == 0 {
		return nil
	}
	var d Duration
	if json.Unmarshal(row.Duration, &d) != nil {
		return nil
	}
	return &d
}

// spellRounds is what a spell counts down from when a fight starts its clock: the rounds it had left, or its duration.
func spellRounds(row db.DndVttActiveSpellView) (int32, bool) {
	if row.RoundsLeft != nil && *row.RoundsLeft > 0 {
		return *row.RoundsLeft, true
	}
	return roundsOf(spellDuration(row))
}

// spellMinutesLeft is the time a spell has left, for a rest; false when it has no end (until dispelled).
func spellMinutesLeft(row db.DndVttActiveSpellView) (int, bool) {
	if row.RoundsLeft != nil {
		return (int(*row.RoundsLeft) + 9) / 10, true
	}
	d := spellDuration(row)
	if d == nil {
		return 0, false
	}
	switch d.Unit {
	case "rounds":
		return (d.Amount + 9) / 10, true
	case "minutes":
		return d.Amount, true
	case "hours":
		return d.Amount * 60, true
	case "days":
		return d.Amount * 24 * 60, true
	}
	return 0, false
}

// casterSlots: each character fighting in f, by its combatant's place in the order (those Away out of it).
func casterSlots(f *fight) map[uuid.UUID]Slot {
	out := map[uuid.UUID]Slot{}
	for i, cb := range f.combatants {
		if ch := f.tokens[cb.TokenID].CharacterID; ch != nil && !cb.MovedAway {
			out[*ch] = *f.slot(i)
		}
	}
	return out
}

// setClock writes a spell's deadline (nil: not counting) and the rounds it has left.
func (c *command) setClock(row db.DndVttActiveSpellView, d *Deadline, left *int32) (db.DndVttActiveSpellView, error) {
	var raw []byte
	if d != nil {
		var err error
		if raw, err = json.Marshal(d); err != nil {
			return row, err
		}
	}
	if _, err := c.q.SetSpellClock(c.ctx, db.SetSpellClockParams{ID: row.ID, CampaignID: row.CampaignID, Deadline: raw,
		RoundsLeft: left, By: c.userID}); err != nil {
		return row, err
	}
	return c.q.ActiveSpell(c.ctx, db.ActiveSpellParams{ID: row.ID, CampaignID: row.CampaignID})
}

// clockOnCast starts a spell cast in a fight under way, when its caster is in it.
func (c *command) clockOnCast(row db.DndVttActiveSpellView) (db.DndVttActiveSpellView, error) {
	f, err := c.loadFight()
	if err != nil || f == nil || f.encounter.Round == 0 {
		return row, err
	}
	slot, fighting := casterSlots(f)[row.CharacterID]
	rounds, counts := spellRounds(row)
	if !fighting || !counts {
		return row, nil
	}
	d := deadlineFor(f.encounter.ID, rounds, AtStart, &slot, f.turn())
	return c.setClock(row, &d, row.RoundsLeft)
}

// startSpellClocks starts the spells of f's characters not counting down in it yet, as of the turn t: a fight
// beginning, a caster joining it, a spell cast before it began.
func (c *command) startSpellClocks(f *fight, t Turn) ([]Event, error) {
	if t.Round == 0 {
		return nil, nil
	}
	casters := casterSlots(f)
	if len(casters) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(casters))
	for id := range casters {
		ids = append(ids, id)
	}
	rows, err := c.q.ActiveSpells(c.ctx, db.ActiveSpellsParams{CampaignID: c.scene.CampaignID, CharacterIds: ids})
	if err != nil {
		return nil, err
	}
	var started []db.DndVttActiveSpellView
	for _, row := range rows {
		if d := spellDeadline(row); d != nil && d.EncounterID == f.encounter.ID {
			continue
		}
		rounds, counts := spellRounds(row)
		if !counts {
			continue
		}
		slot := casters[row.CharacterID]
		d := deadlineFor(f.encounter.ID, rounds, AtStart, &slot, t)
		updated, err := c.setClock(row, &d, row.RoundsLeft)
		if err != nil {
			return nil, err
		}
		started = append(started, updated)
	}
	return c.spellsUpdated(started)
}

// fightSpells are the campaign's active spells counting down in f.
func (c *command) fightSpells(f *fight) ([]db.DndVttActiveSpellView, error) {
	rows, err := c.q.ActiveSpells(c.ctx, db.ActiveSpellsParams{CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, row := range rows {
		if d := spellDeadline(row); d != nil && d.EncounterID == f.encounter.ID {
			out = append(out, row)
		}
	}
	return out, nil
}

// expireSpells ends the spells whose time runs out as the turn moves on (step).
func (c *command) expireSpells(f *fight, step turnStep) ([]Event, error) {
	rows, err := c.fightSpells(f)
	if err != nil {
		return nil, err
	}
	var due []db.DndVttActiveSpellView
	for _, row := range rows {
		if step.due(spellDeadline(row)) {
			due = append(due, row)
		}
	}
	return c.endSpells(due, EndedByTime)
}

// stopSpellClocks keeps what each spell counting down in f has left, as the fight ends.
func (c *command) stopSpellClocks(f *fight) ([]Event, error) {
	rows, err := c.fightSpells(f)
	if err != nil {
		return nil, err
	}
	turn := f.turn()
	stopped := make([]db.DndVttActiveSpellView, 0, len(rows))
	for _, row := range rows {
		d := spellDeadline(row)
		var anchor *Slot
		if d.CombatantID != nil {
			if i := f.index(*d.CombatantID); i >= 0 {
				anchor = f.slot(i)
			}
		}
		left := roundsLeft(*d, anchor, turn)
		updated, err := c.setClock(row, nil, &left)
		if err != nil {
			return nil, err
		}
		stopped = append(stopped, updated)
	}
	return c.spellsUpdated(stopped)
}

// restEndsSpells ends the resting characters' spells with no more time left than the rest takes.
func (c *command) restEndsSpells(characterIDs []uuid.UUID, kind string) ([]Event, error) {
	rows, err := c.q.ActiveSpells(c.ctx, db.ActiveSpellsParams{CampaignID: c.scene.CampaignID, CharacterIds: characterIDs})
	if err != nil {
		return nil, err
	}
	var over []db.DndVttActiveSpellView
	for _, row := range rows {
		if left, ends := spellMinutesLeft(row); ends && left <= restMinutes[kind] {
			over = append(over, row)
		}
	}
	return c.endSpells(over, EndedByTime)
}

// spellsUpdated is a spell.updated for each, with its areas.
func (c *command) spellsUpdated(rows []db.DndVttActiveSpellView) ([]Event, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	areas, err := c.q.ActiveSpellAreas(c.ctx, db.ActiveSpellAreasParams{Ids: ids, CampaignID: c.scene.CampaignID})
	if err != nil {
		return nil, err
	}
	bySpell := map[uuid.UUID][]uuid.UUID{}
	for _, a := range areas {
		if a.ActiveSpellID != nil {
			bySpell[*a.ActiveSpellID] = append(bySpell[*a.ActiveSpellID], a.ID)
		}
	}
	events := make([]Event, 0, len(rows))
	for _, row := range rows {
		e, err := c.campaignEvent(SpellUpdated, activeSpellPayload{Spell: activeSpellRecord(row, bySpell[row.ID])})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}
