package tabletop

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func spellLasting(t *testing.T, d *Duration, roundsLeft *int32) db.DndVttActiveSpellView {
	t.Helper()
	row := db.DndVttActiveSpellView{RoundsLeft: roundsLeft}
	if d != nil {
		raw, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		row.Duration = raw
	}
	return row
}

func TestSpellRounds(t *testing.T) {
	if rounds, ok := spellRounds(spellLasting(t, &Duration{Amount: 1, Unit: "minutes"}, nil)); !ok || rounds != 10 {
		t.Errorf("a minute is 10 rounds: %d %v", rounds, ok)
	}
	if rounds, ok := spellRounds(spellLasting(t, &Duration{Amount: 1, Unit: "minutes"}, ptr(int32(6)))); !ok || rounds != 6 {
		t.Errorf("the next fight carries on from what's left: %d %v", rounds, ok)
	}
	if _, ok := spellRounds(spellLasting(t, &Duration{Amount: 8, Unit: "hours"}, nil)); ok {
		t.Error("hours stay a label in a fight, as an effect's")
	}
	if _, ok := spellRounds(spellLasting(t, nil, nil)); ok {
		t.Error("until dispelled: nothing to count")
	}
}

func TestRestsEndShortSpells(t *testing.T) {
	cases := []struct {
		name       string
		lasting    *Duration
		left       *int32
		short, end bool
	}{
		{"Bless, 6 rounds left", &Duration{Amount: 1, Unit: "minutes"}, ptr(int32(6)), true, true},
		{"Hunter's Mark, an hour", &Duration{Amount: 1, Unit: "hours"}, nil, true, true},
		{"Mage Armor, 8 hours", &Duration{Amount: 8, Unit: "hours"}, nil, false, true},
		{"Mind Blank, a day", &Duration{Amount: 1, Unit: "days"}, nil, false, false},
		{"until dispelled", nil, nil, false, false},
	}
	for _, tc := range cases {
		left, ends := spellMinutesLeft(spellLasting(t, tc.lasting, tc.left))
		short, long := ends && left <= restMinutes[RestShort], ends && left <= restMinutes[RestLong]
		if short != tc.short || long != tc.end {
			t.Errorf("%s: a short rest ends it %v (want %v), a long one %v (want %v)", tc.name, short, tc.short, long, tc.end)
		}
	}
}

func TestSpellDeadlineRoundTrip(t *testing.T) {
	anchor := Slot{ID: uuid.New(), Sort: 2}
	// Bless cast on its caster's turn in round 3, 10 rounds: it ends at the start of that turn in round 13
	d := deadlineFor(uuid.New(), 10, AtStart, &anchor, Turn{Round: 3, CombatantID: &anchor.ID, Sort: 2})
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	got := spellDeadline(db.DndVttActiveSpellView{Deadline: raw})
	if got == nil || got.Round != 13 || *got.CombatantID != anchor.ID {
		t.Errorf("kept as cast: %+v", got)
	}
	if left := roundsLeft(*got, &anchor, Turn{Round: 5, CombatantID: &anchor.ID, Sort: 2}); left != 8 {
		t.Errorf("two rounds on, 8 left: %d", left)
	}
}
