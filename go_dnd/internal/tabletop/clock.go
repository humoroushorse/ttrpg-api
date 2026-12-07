package tabletop

import (
	"cmp"
	"slices"

	"github.com/google/uuid"
)

// The encounter clock, pure, so a second game system can reuse it.

type Slot struct {
	ID   uuid.UUID
	Sort int32
}

// Turn: CombatantID is nil when that combatant left during its turn; the turn then sits just after the
// combatant at Sort.
type Turn struct {
	Round       int32
	CombatantID *uuid.UUID
	Sort        int32
}

func turnAt(round int32, s Slot) Turn {
	id := s.ID
	return Turn{Round: round, CombatantID: &id, Sort: s.Sort}
}

func (t Turn) is(id uuid.UUID) bool { return t.CombatantID != nil && *t.CombatantID == id }

// ahead: in round 0 everyone's is.
func (t Turn) ahead(s Slot) bool {
	if t.Round == 0 {
		return true
	}
	if s.Sort != t.Sort {
		return s.Sort > t.Sort
	}
	return t.CombatantID != nil && compareIDs(s.ID, *t.CombatantID) > 0
}

func (t Turn) behind(s Slot) bool {
	if t.Round == 0 {
		return false
	}
	if s.Sort != t.Sort {
		return s.Sort < t.Sort
	}
	return t.CombatantID == nil || compareIDs(s.ID, *t.CombatantID) < 0
}

// compareIDs: byte by byte, as Postgres orders uuids, so ties break the same way in Go and SQL.
func compareIDs(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }

func sortSlots(slots []Slot) []Slot {
	out := slices.Clone(slots)
	slices.SortFunc(out, func(a, b Slot) int {
		if c := cmp.Compare(a.Sort, b.Sort); c != 0 {
			return c
		}
		return compareIDs(a.ID, b.ID)
	})
	return out
}

// nextTurn skips nobody: a character at 0 hit points still makes its death saves.
func nextTurn(slots []Slot, t Turn) (Turn, bool) {
	order := sortSlots(slots)
	if len(order) == 0 {
		return t, false
	}
	if t.Round > 0 {
		for _, s := range order {
			if t.ahead(s) {
				return turnAt(t.Round, s), true
			}
		}
	}
	return turnAt(t.Round+1, order[0]), true
}

// previousTurn is turn.previous's fallback, for when the turn it came from has left the fight or its
// event is gone from the log.
func previousTurn(slots []Slot, t Turn) (Turn, bool) {
	order := sortSlots(slots)
	if t.Round == 0 || len(order) == 0 {
		return t, false
	}
	for i := len(order) - 1; i >= 0; i-- {
		if t.behind(order[i]) {
			return turnAt(t.Round, order[i]), true
		}
	}
	if t.Round == 1 {
		return t, false
	}
	return turnAt(t.Round-1, order[len(order)-1]), true
}

type Rank struct {
	Initiative int32
	Bonus      int32
}

func (r Rank) above(o Rank) bool {
	return r.Initiative > o.Initiative || (r.Initiative == o.Initiative && r.Bonus > o.Bonus)
}

// compareRanks: 0 for an exact tie, so a stable sort keeps tied combatants where they were.
func compareRanks(a, b *Rank) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	case a.above(*b):
		return -1
	case b.above(*a):
		return 1
	}
	return 0
}

// Rank is nil while it hasn't rolled.
type Ranked struct {
	ID   uuid.UUID
	Rank *Rank
}

// placeByRank moves only the newcomer, so the others keep their places, a DM's drags too. Exact ties
// get a random place among them.
func placeByRank(order []Ranked, r *Rank, tiebreak func(n int) int) int {
	if r == nil {
		return len(order)
	}
	i := 0
	for i < len(order) && order[i].Rank != nil && !r.above(*order[i].Rank) {
		i++
	}
	tied := 0
	for j := i - 1; j >= 0 && order[j].Rank != nil && *order[j].Rank == *r; j-- {
		tied++
	}
	return i - tied + tiebreak(tied+1)
}

// reorder: when the turn's combatant has left, the turn goes just after the nearest one before it still
// in the fight (-1: before everyone).
func reorder(before []Slot, after []uuid.UUID, t Turn) ([]Slot, Turn) {
	out := make([]Slot, len(after))
	index := make(map[uuid.UUID]int32, len(after))
	for i, id := range after {
		out[i] = Slot{ID: id, Sort: int32(i)}
		index[id] = int32(i)
	}
	if t.Round == 0 {
		return out, t
	}
	if t.CombatantID != nil {
		if i, ok := index[*t.CombatantID]; ok {
			t.Sort = i
			return out, t
		}
	}
	old := sortSlots(before)
	place := int32(-1)
	for i := len(old) - 1; i >= 0; i-- {
		if j, ok := index[old[i].ID]; ok && t.behind(old[i]) {
			place = j
			break
		}
	}
	return out, Turn{Round: t.Round, Sort: place}
}

const (
	AtStart = "start"
	AtEnd   = "end"
)

// Deadline is stored on the effect, so nothing is rewritten each round. Without a combatant it's the
// start of a round.
type Deadline struct {
	EncounterID uuid.UUID  `json:"encounter_id"`
	Round       int32      `json:"round"`
	CombatantID *uuid.UUID `json:"combatant_id"`
	At          string     `json:"at"`
}

// roundsOf: hours and days stay labels.
func roundsOf(d *Duration) (int32, bool) {
	if d == nil {
		return 0, false
	}
	switch d.Unit {
	case "rounds":
		return int32(d.Amount), true
	case "minutes":
		return int32(d.Amount) * 10, true
	}
	return 0, false
}

// deadlineFor: the rounds-th start (or end) of the anchor's turn still to come. Bless for 10 rounds cast
// on the caster's turn in round 3 ends at its start in round 13; Shield cast before the caster's turn ends
// at its start that round.
func deadlineFor(encounterID uuid.UUID, rounds int32, at string, anchor *Slot, t Turn) Deadline {
	d := Deadline{EncounterID: encounterID, At: at}
	if anchor == nil {
		d.At, d.Round = AtStart, t.Round+rounds
		return d
	}
	id := anchor.ID
	d.CombatantID = &id
	base := max(t.Round, 1)
	if t.ahead(*anchor) {
		d.Round = base + rounds - 1
	} else {
		d.Round = base + rounds
	}
	return d
}

// roundsLeft is deadlineFor backwards. anchor is nil when its combatant left the fight.
func roundsLeft(d Deadline, anchor *Slot, t Turn) int32 {
	if d.CombatantID == nil || anchor == nil {
		return max(d.Round-t.Round, 1)
	}
	base := max(t.Round, 1)
	if t.ahead(*anchor) {
		return max(d.Round-base+1, 1)
	}
	return max(d.Round-base, 1)
}

func asLabel(rounds int32) Duration {
	if rounds >= 10 && rounds%10 == 0 {
		return Duration{Amount: int(rounds / 10), Unit: "minutes"}
	}
	return Duration{Amount: int(max(rounds, 1)), Unit: "rounds"}
}

type turnStep struct {
	encounterID uuid.UUID
	from, to    Turn
	inFight     func(combatantID uuid.UUID) bool
}

// due: a deadline already passed (its anchor dragged past a turn) ends at the next of these it meets.
func (s turnStep) due(d *Deadline) bool {
	if d == nil || d.EncounterID != s.encounterID {
		return false
	}
	anchored := func(t Turn) bool { return d.CombatantID != nil && t.is(*d.CombatantID) && d.Round <= t.Round }
	switch {
	case d.At == AtEnd && s.from.Round > 0 && anchored(s.from):
		return true
	case s.to.Round > s.from.Round && d.Round <= s.to.Round && (d.CombatantID == nil || !s.inFight(*d.CombatantID)):
		return true
	case d.At == AtStart && anchored(s.to):
		return true
	}
	return false
}

func (s turnStep) split(list []Effect) (kept, ended []Effect) {
	kept = []Effect{}
	for _, e := range list {
		if s.due(e.Deadline) {
			ended = append(ended, e)
		} else {
			kept = append(kept, e)
		}
	}
	return kept, ended
}
