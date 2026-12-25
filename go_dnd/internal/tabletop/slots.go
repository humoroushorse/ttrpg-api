package tabletop

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/httpx"
)

// Spell slots (docs/vtt/lld-dnd.md, "Casting from the sheet and active spells"): how many a character has used per
// level, and its pact slots, in its play state. The sheet says how many it has (CharacterStats). A cast spends one, a
// rest gives them back, and slots.update sets them by hand (the frame's pips); health.undo undoes any of these.

// Slot and rest command types.
const (
	SlotsUpdate = "slots.update"
	Rest        = "rest"
)

// What a cast spends.
const (
	SlotSpell = "slot"
	SlotPact  = "pact"
	SlotNone  = "none"
)

// Rests.
const (
	RestShort = "short"
	RestLong  = "long"
)

// maxSlotsUsed is the most a level's count may say, whatever the sheet: a slot from an item, a DM's gift.
const maxSlotsUsed = 20

// ordinal is a spell level as people say it: 1st, 2nd, 3rd, 4th.
func ordinal(n int) string {
	switch n {
	case 1:
		return "1st"
	case 2:
		return "2nd"
	case 3:
		return "3rd"
	}
	return fmt.Sprintf("%dth", n)
}

// usedAt is how many level's slots are used.
func (p PlayState) usedAt(level int) int16 {
	if level < 1 || level > len(p.SlotsUsed) {
		return 0
	}
	return p.SlotsUsed[level-1]
}

// withUsed is p with level's count set, the list grown to reach it and trimmed of levels with none used at its end,
// so a slot given back reads as none used.
func (p PlayState) withUsed(level int, n int16) PlayState {
	used := append([]int16(nil), p.SlotsUsed...)
	for len(used) < level {
		used = append(used, 0)
	}
	used[level-1] = n
	for len(used) > 0 && used[len(used)-1] == 0 {
		used = used[:len(used)-1]
	}
	p.SlotsUsed = used
	return p
}

// spend is p after a cast at level spends slot: a slot of that level, a pact slot (at the pact slots' level), or
// nothing. stats nil: the sheet couldn't be read, so its totals aren't checked.
func spend(p PlayState, stats *CharacterStats, slot string, level int) (PlayState, error) {
	if level == 0 && slot != SlotNone {
		return p, httpx.Unprocessable("slot: a cantrip spends none")
	}
	switch slot {
	case SlotNone:
		return p, nil
	case SlotSpell:
		used := p.usedAt(level)
		if stats != nil {
			have := 0
			if level <= len(stats.Slots) {
				have = stats.Slots[level-1]
			}
			if int(used) >= have {
				return p, httpx.Conflict("no %s-level slot left: cast it without a slot", ordinal(level))
			}
		}
		return p.withUsed(level, used+1), nil
	case SlotPact:
		if stats != nil {
			if stats.PactSlots == 0 {
				return p, httpx.Unprocessable("slot: the character has no pact slots")
			}
			if level != stats.PactSlotLevel {
				return p, httpx.Unprocessable("level: pact slots cast at %s level", ordinal(stats.PactSlotLevel))
			}
			if int(p.PactSlotsUsed) >= stats.PactSlots {
				return p, httpx.Conflict("no pact slot left: cast it without a slot")
			}
		}
		p.PactSlotsUsed++
		return p, nil
	}
	return p, oneOf("slot", slot, SlotSpell, SlotPact, SlotNone)
}

// refund gives back what a cast at level spent (a cancelled cast), never below none.
func refund(p PlayState, slot string, level int) PlayState {
	switch slot {
	case SlotSpell:
		if used := p.usedAt(level); used > 0 {
			return p.withUsed(level, used-1)
		}
	case SlotPact:
		if p.PactSlotsUsed > 0 {
			p.PactSlotsUsed--
		}
	}
	return p
}

// rested is p after a rest: a long one gives back every slot, a short one the pact slots.
func rested(p PlayState, kind string) PlayState {
	p.PactSlotsUsed = 0
	if kind == RestLong {
		p.SlotsUsed = nil
	}
	return p
}

// slotTarget is the character a slot command names, for whoever may change its play state.
func (c *command) slotTarget(id uuid.UUID) (target, error) {
	if !c.viewer.Known[id] {
		return target{}, httpx.Unprocessable("character_id: not a character in this campaign")
	}
	if !c.viewer.fullHealth(id) {
		return target{}, httpx.Forbidden("only the campaign's DMs and its player can change its spell slots")
	}
	return c.reload(target{characterID: &id})
}

// updateSlots is slots.update: the slots used per level (slots_used, levels 1 to 9) and the pact slots used, as the
// frame's pips set them.
func (c *command) updateSlots() (Event, error) {
	var id uuid.UUID
	if present, err := c.f.decode("character_id", &id, false); err != nil || !present {
		return Event{}, firstErr(err, httpx.Unprocessable("character_id: field required"))
	}
	t, err := c.slotTarget(id)
	if err != nil {
		return Event{}, err
	}
	after, err := c.f.slotsChange(t.state)
	if err != nil {
		return Event{}, err
	}
	return c.save(t, after)
}

// slotsChange is before with slots.update's slots_used and pact_slots_used.
func (f fields) slotsChange(before PlayState) (PlayState, error) {
	after := before
	var used []int16
	present, err := f.decode("slots_used", &used, false)
	if err != nil {
		return before, err
	}
	if present {
		if len(used) > 9 {
			return before, httpx.Unprocessable("slots_used: levels 1 to 9, at most 9")
		}
		for i, n := range used {
			if n < 0 || n > maxSlotsUsed {
				return before, httpx.Unprocessable("slots_used[%d] must be 0 to %d", i, maxSlotsUsed)
			}
		}
		after.SlotsUsed = used
	}
	var pact int16
	pactPresent, err := f.decode("pact_slots_used", &pact, false)
	if err != nil {
		return before, err
	}
	if pactPresent {
		if pact < 0 || pact > maxSlotsUsed {
			return before, httpx.Unprocessable("pact_slots_used must be 0 to %d", maxSlotsUsed)
		}
		after.PactSlotsUsed = pact
	}
	if !present && !pactPresent {
		return before, httpx.Unprocessable("nothing to change: slots_used or pact_slots_used")
	}
	return after, nil
}

// rest is rest (short or long) for the characters named: their slots and limited uses back, a long rest every one, a
// short rest the pact slots and each use's short_rest_regains. DMs rest anyone (the party); players their own
// characters. A DM's moves the campaign's clock on, when it has an exact time.
func (c *command) rest() ([]Event, error) {
	var kind string
	if present, err := c.f.decode("rest", &kind, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("rest: field required, short or long"))
	}
	if err := oneOf("rest", kind, RestShort, RestLong); err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	if present, err := c.f.decode("character_ids", &ids, false); err != nil || !present || len(ids) == 0 {
		return nil, firstErr(err, httpx.Unprocessable("character_ids: one or more characters"))
	}
	if len(ids) > 50 {
		return nil, httpx.Unprocessable("character_ids: at most 50")
	}
	var events []Event
	var resting []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		resting = append(resting, id)
		t, err := c.slotTarget(id)
		if err != nil {
			return nil, err
		}
		after := rested(t.state, kind)
		uses, usesBack, err := c.restUses(id, t.state.UsesUsed, kind)
		if err != nil {
			return nil, err
		}
		after.UsesUsed = uses
		if !usesBack && after.PactSlotsUsed == t.state.PactSlotsUsed && len(after.SlotsUsed) == len(t.state.SlotsUsed) {
			continue // nothing used: nothing to give back
		}
		e, err := c.save(t, after)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	ended, err := c.restEndsSpells(resting, kind)
	if err != nil {
		return nil, err
	}
	if err := c.logRest(resting, kind); err != nil {
		return nil, err
	}
	// once for the party, however many rest
	moved, err := c.restWorldClock(kind)
	return append(append(events, ended...), moved...), err
}
