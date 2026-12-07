package tabletop

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// ids that sort a < b < c < d < x, as Postgres orders uuids
var (
	idA = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	idB = uuid.MustParse("00000000-0000-0000-0000-00000000000b")
	idC = uuid.MustParse("00000000-0000-0000-0000-00000000000c")
	idD = uuid.MustParse("00000000-0000-0000-0000-00000000000d")
	idX = uuid.MustParse("00000000-0000-0000-0000-0000000000ff")
)

func on(round int32, id uuid.UUID, sort int32) Turn {
	return Turn{Round: round, CombatantID: &id, Sort: sort}
}

// left is a turn whose combatant left the fight during it, at sort
func left(round, sort int32) Turn { return Turn{Round: round, Sort: sort} }

func sameTurn(a, b Turn) bool {
	return a.Round == b.Round && a.Sort == b.Sort &&
		((a.CombatantID == nil && b.CombatantID == nil) ||
			(a.CombatantID != nil && b.CombatantID != nil && *a.CombatantID == *b.CombatantID))
}

func TestNextTurn(t *testing.T) {
	abc := []Slot{{idC, 2}, {idA, 0}, {idB, 1}}
	cases := []struct {
		name  string
		slots []Slot
		from  Turn
		want  Turn
		ok    bool
	}{
		{"nobody in the fight", nil, Turn{}, Turn{}, false},
		{"round 0 begins round 1 with the first", abc, Turn{}, on(1, idA, 0), true},
		{"the next in the order", abc, on(2, idA, 0), on(2, idB, 1), true},
		{"after the last, the next round's first", abc, on(2, idC, 2), on(3, idA, 0), true},
		{"the current one left: the one after its place", []Slot{{idA, 0}, {idC, 2}}, left(2, 1), on(2, idC, 2), true},
		{"the last one left: the next round", []Slot{{idA, 0}, {idB, 1}}, left(2, 2), on(3, idA, 0), true},
		{"a tie in sort goes by id", []Slot{{idB, 1}, {idA, 1}}, on(1, idA, 1), on(1, idB, 1), true},
		{"the only one goes again next round", []Slot{{idA, 0}}, on(4, idA, 0), on(5, idA, 0), true},
	}
	for _, c := range cases {
		got, ok := nextTurn(c.slots, c.from)
		if ok != c.ok || (ok && !sameTurn(got, c.want)) {
			t.Errorf("%s: got %+v %v, want %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestPreviousTurn(t *testing.T) {
	abc := []Slot{{idA, 0}, {idB, 1}, {idC, 2}}
	cases := []struct {
		name  string
		slots []Slot
		from  Turn
		want  Turn
		ok    bool
	}{
		{"round 0 has no turn", abc, Turn{}, Turn{}, false},
		{"the fight's first turn", abc, on(1, idA, 0), Turn{}, false},
		{"the one before in the order", abc, on(2, idB, 1), on(2, idA, 0), true},
		{"the first goes back to the last of the round before", abc, on(2, idA, 0), on(1, idC, 2), true},
		{"the current one left: the one before its place", []Slot{{idA, 0}, {idC, 2}}, left(2, 1), on(2, idA, 0), true},
		{"after a renumber, the place is the one before it", []Slot{{idA, 0}, {idC, 1}}, left(2, 0), on(2, idA, 0), true},
	}
	for _, c := range cases {
		got, ok := previousTurn(c.slots, c.from)
		if ok != c.ok || (ok && !sameTurn(got, c.want)) {
			t.Errorf("%s: got %+v %v, want %+v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestPlaceByRank(t *testing.T) {
	order := []Ranked{
		{idA, &Rank{Initiative: 18, Bonus: 2}},
		{idB, &Rank{Initiative: 15, Bonus: 1}},
		{idC, &Rank{Initiative: 15, Bonus: 1}},
		{idD, nil},
	}
	first := func(int) int { return 0 }
	last := func(n int) int { return n - 1 }
	cases := []struct {
		name     string
		rank     *Rank
		tiebreak func(int) int
		want     int
	}{
		{"highest goes first", &Rank{20, 0}, first, 0},
		{"a higher bonus wins a tie in the total", &Rank{15, 3}, first, 1},
		{"a lower bonus loses it", &Rank{15, 0}, first, 3},
		{"an exact tie: the random place can be first among them", &Rank{15, 1}, first, 1},
		{"or last among them", &Rank{15, 1}, last, 3},
		{"below everyone who rolled, above who hasn't", &Rank{2, 0}, first, 3},
		{"not rolled goes last", nil, first, 4},
	}
	for _, c := range cases {
		if got := placeByRank(order, c.rank, c.tiebreak); got != c.want {
			t.Errorf("%s: at %d, want %d", c.name, got, c.want)
		}
	}
}

func TestCompareRanks(t *testing.T) {
	order := []Ranked{
		{idA, nil},
		{idB, &Rank{Initiative: 12, Bonus: 1}},
		{idC, &Rank{Initiative: 18, Bonus: 0}},
		{idD, &Rank{Initiative: 12, Bonus: 3}},
		{idX, &Rank{Initiative: 12, Bonus: 1}},
	}
	slices.SortStableFunc(order, func(a, b Ranked) int { return compareRanks(a.Rank, b.Rank) })
	got := make([]uuid.UUID, len(order))
	for i, r := range order {
		got[i] = r.ID
	}
	// 18, then 12 by bonus (3, then the two 1s as they were), then not rolled
	if want := []uuid.UUID{idC, idD, idB, idX, idA}; !slices.Equal(got, want) {
		t.Errorf("sorted by initiative: %v, want %v", got, want)
	}
}

func TestReorder(t *testing.T) {
	before := []Slot{{idA, 0}, {idB, 1}, {idC, 2}}
	slots, turn := reorder(before, []uuid.UUID{idC, idA, idB}, on(2, idB, 1))
	if !slices.Equal(slots, []Slot{{idC, 0}, {idA, 1}, {idB, 2}}) || !sameTurn(turn, on(2, idB, 2)) {
		t.Errorf("a drag renumbers and the turn follows its combatant: %v, %+v", slots, turn)
	}
	// the current one leaves as another joins: the turn sits after the one before it, so the next is c
	slots, turn = reorder(before, []uuid.UUID{idA, idC, idX}, on(2, idB, 1))
	if !sameTurn(turn, left(2, 0)) {
		t.Errorf("the turn's combatant left: its place is after a (0), got %+v", turn)
	}
	if next, _ := nextTurn(slots, turn); !next.is(idC) {
		t.Errorf("the next after the place b left is c, got %+v", next)
	}
	// it was first: before everyone, so the next is the new first
	slots, turn = reorder(before, []uuid.UUID{idB, idC}, on(3, idA, 0))
	if next, _ := nextTurn(slots, turn); turn.Sort != -1 || !sameTurn(next, on(3, idB, 0)) {
		t.Errorf("the first left: place -1, next b in the same round; got %+v, next %+v", turn, next)
	}
	// round 0 has no turn to move
	if _, turn = reorder(before, []uuid.UUID{idB, idA}, Turn{}); !sameTurn(turn, Turn{}) {
		t.Errorf("round 0 keeps no turn, got %+v", turn)
	}
}

func TestDeadlines(t *testing.T) {
	enc := uuid.New()
	a, b, c := Slot{idA, 0}, Slot{idB, 1}, Slot{idC, 2}
	cases := []struct {
		name   string
		rounds int32
		at     string
		anchor *Slot
		now    Turn
		round  int32
	}{
		{"Bless, 10 rounds on the caster's own turn", 10, AtStart, &b, on(3, idB, 1), 13},
		{"Shield, 1 round, cast before the caster's turn", 1, AtStart, &c, on(3, idB, 1), 3},
		{"until the end of your next turn, on your turn", 1, AtEnd, &b, on(3, idB, 1), 4},
		{"1 round, cast after the caster's turn", 1, AtStart, &a, on(3, idB, 1), 4},
		{"before the fight: counted from round 1", 10, AtStart, &a, Turn{}, 10},
		{"no anchor: the start of a round", 2, AtStart, nil, on(3, idB, 1), 5},
	}
	for _, x := range cases {
		d := deadlineFor(enc, x.rounds, x.at, x.anchor, x.now)
		if d.Round != x.round || d.EncounterID != enc || (x.anchor == nil) != (d.CombatantID == nil) {
			t.Errorf("%s: ends in round %d (%+v), want %d", x.name, d.Round, d, x.round)
		}
		if left := roundsLeft(d, x.anchor, x.now); left != x.rounds {
			t.Errorf("%s: %d rounds left right after, want %d", x.name, left, x.rounds)
		}
	}
	if got := roundsLeft(Deadline{Round: 5, CombatantID: &idX}, nil, on(4, idA, 0)); got != 1 {
		t.Errorf("an anchor that left: what's left counts in rounds, got %d", got)
	}
	for rounds, want := range map[int32]Duration{40: {4, "minutes"}, 10: {1, "minutes"}, 15: {15, "rounds"}, 0: {1, "rounds"}} {
		if got := asLabel(rounds); got != want {
			t.Errorf("%d rounds as a label: %+v, want %+v", rounds, got, want)
		}
	}
	for _, d := range []struct {
		in     *Duration
		rounds int32
		ok     bool
	}{{&Duration{3, "rounds"}, 3, true}, {&Duration{1, "minutes"}, 10, true}, {&Duration{1, "hours"}, 0, false}, {nil, 0, false}} {
		if rounds, ok := roundsOf(d.in); rounds != d.rounds || ok != d.ok {
			t.Errorf("%+v in rounds: %d %v", d.in, rounds, ok)
		}
	}
}

func TestDueEffects(t *testing.T) {
	enc := uuid.New()
	inFight := func(id uuid.UUID) bool { return id != idX }
	deadline := func(id *uuid.UUID, at string, round int32) *Deadline {
		return &Deadline{EncounterID: enc, Round: round, CombatantID: id, At: at}
	}
	aToB := turnStep{encounterID: enc, from: on(3, idA, 0), to: on(3, idB, 1), inFight: inFight}
	cToA := turnStep{encounterID: enc, from: on(3, idC, 2), to: on(4, idA, 0), inFight: inFight}
	begin := turnStep{encounterID: enc, from: Turn{}, to: on(1, idA, 0), inFight: inFight}
	cases := []struct {
		name string
		step turnStep
		d    *Deadline
		due  bool
	}{
		{"no deadline", aToB, nil, false},
		{"another encounter's", aToB, &Deadline{EncounterID: uuid.New(), Round: 3, CombatantID: &idA, At: AtEnd}, false},
		{"the end of the turn that ends", aToB, deadline(&idA, AtEnd, 3), true},
		{"not the start of the turn that ends", aToB, deadline(&idA, AtStart, 3), false},
		{"the start of the turn that starts", aToB, deadline(&idB, AtStart, 3), true},
		{"not the end of the turn that starts", aToB, deadline(&idB, AtEnd, 3), false},
		{"a later round's", aToB, deadline(&idB, AtStart, 4), false},
		{"one already passed ends at the next it meets", aToB, deadline(&idB, AtStart, 2), true},
		{"a new round: an anchor that left", cToA, deadline(&idX, AtEnd, 4), true},
		{"a new round: an anchor in the fight waits for its turn", cToA, deadline(&idB, AtStart, 4), false},
		{"a new round: no anchor", cToA, deadline(nil, AtStart, 4), true},
		{"no anchor, mid-round", aToB, deadline(nil, AtStart, 4), false},
		{"beginning ends no one's turn", begin, deadline(&idA, AtEnd, 1), false},
		{"beginning starts the first turn", begin, deadline(&idA, AtStart, 1), true},
	}
	for _, c := range cases {
		if got := c.step.due(c.d); got != c.due {
			t.Errorf("%s: due %v, want %v", c.name, got, c.due)
		}
	}
	bless := Effect{ID: uuid.New(), Name: "Bless", Deadline: deadline(&idB, AtStart, 3)}
	prone := Effect{ID: uuid.New(), Name: "Prone"}
	kept, ended := aToB.split([]Effect{bless, prone})
	if len(kept) != 1 || kept[0].ID != prone.ID || len(ended) != 1 || ended[0].ID != bless.ID {
		t.Errorf("Bless ends at the start of b's turn and Prone stays: kept %v, ended %v", kept, ended)
	}
	if kept, ended := aToB.split(nil); kept == nil || len(ended) != 0 {
		t.Errorf("nothing to end keeps an empty list, not null: %v, %v", kept, ended)
	}
}
