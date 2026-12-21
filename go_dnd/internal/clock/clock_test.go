package clock

import (
	"reflect"
	"testing"
)

func TestAtAndNext(t *testing.T) {
	parts := DefaultParts()
	if got := At(parts, 18*60+30).Name; got != "Twilight" {
		t.Errorf("18:30 is %s", got)
	}
	if got := At(parts, 2*60).Name; got != "Midnight" {
		t.Errorf("02:00 is %s", got)
	}
	if got := Next(parts, Time{Day: 3, Minute: 22 * 60}); got != (Time{Day: 4, Minute: 0}) {
		t.Errorf("after Night: %+v", got)
	}
	if got := Next(parts, Time{Day: 3, Minute: 5*60 + 15}); got != (Time{Day: 3, Minute: 7 * 60}) {
		t.Errorf("after 05:15: %+v", got)
	}
}

func TestPassing(t *testing.T) {
	parts := DefaultParts()
	got := Passing(parts, Time{Day: 1, Minute: 22 * 60}, Time{Day: 2, Minute: 7 * 60})
	want := []Passed{{Kind: PassedMidnight, Day: 2}, {Kind: PassedDawn, Day: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a night: %+v", got)
	}
	if got := Passing(parts, Time{Day: 1, Minute: 7 * 60}, Time{Day: 5, Minute: 4 * 60}); len(got) != 3 {
		t.Errorf("four days: each once, got %+v", got)
	}
	if got := Passing(parts, Time{Day: 2, Minute: 7 * 60}, Time{Day: 1, Minute: 7 * 60}); got != nil {
		t.Errorf("back: %+v", got)
	}
	if got := Passing(parts, Time{Day: 1, Minute: 5 * 60}, Time{Day: 1, Minute: 6 * 60}); got != nil {
		t.Errorf("from dawn itself: %+v", got)
	}
}

func TestCheck(t *testing.T) {
	if _, err := Check(DefaultParts()); err != nil {
		t.Fatal(err)
	}
	bad := [][]Part{
		{},
		{{Name: "", Start: 0}},
		{{Name: "A", Start: 7}},
		{{Name: "A", Start: 0}, {Name: "a", Start: 60}},
		{{Name: "A", Start: 0}, {Name: "B", Start: 0}},
		{{Name: "A", Start: 0, Role: RoleDawn}, {Name: "B", Start: 60, Role: RoleDawn}},
		{{Name: "A", Start: 0, Role: "noon"}},
	}
	for _, parts := range bad {
		if _, err := Check(parts); err == nil {
			t.Errorf("Check(%+v) took them", parts)
		}
	}
}
