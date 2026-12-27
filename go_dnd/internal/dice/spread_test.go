package dice

import (
	"math"
	"testing"
)

func TestSpreadOf(t *testing.T) {
	cases := []struct {
		text     string
		mode     string
		min, max int
		average  float64
	}{
		{"2d6 + 3", Normal, 5, 15, 10},
		{"1d8 - 1d4 + 2", Normal, -1, 9, 4},
		{"1d20 + 5", Advantage, 6, 25, 13.825 + 5},
		{"1d20 + 5", Disadvantage, 6, 25, 7.175 + 5},
		{"1d20 adv", Normal, 1, 20, 13.825},
		{"2d20kh1", Normal, 1, 20, 13.825},
		{"4d6kh3", Normal, 3, 18, 12.244598765},
		{"1d20 + 1d4[Bless] + 3", Advantage, 5, 27, 13.825 + 2.5 + 3},
	}
	for _, c := range cases {
		e, err := ParseLine(c.text)
		if err != nil {
			t.Fatalf("ParseLine(%q): %v", c.text, err)
		}
		mode := c.mode
		if e.Mode != Normal {
			mode = e.Mode
		}
		got, err := SpreadOf(e.Expression, mode)
		if err != nil {
			t.Fatalf("SpreadOf(%q): %v", c.text, err)
		}
		if got.Min != c.min || got.Max != c.max || math.Abs(got.Average-c.average) > 1e-6 {
			t.Errorf("SpreadOf(%q, %s) = %+v, want %d to %d, average %v", c.text, mode, got, c.min, c.max, c.average)
		}
	}
}

func TestSpreadOfRefuses(t *testing.T) {
	e, _ := Parse("2d6")
	if _, err := SpreadOf(e, Advantage); err == nil {
		t.Error("advantage with no d20: want an error")
	}
	if _, err := SpreadOf(Expression{{Sign: 1, Ref: "DEX"}, {Sign: 1, Count: 1, Sides: 6}}, Normal); err == nil {
		t.Error("an unresolved reference: want an error")
	}
}

func TestDoubled(t *testing.T) {
	e, _ := Parse("1d8 + 2d6[fire] + 3")
	got, err := SpreadOf(e.Doubled(), Normal)
	if err != nil {
		t.Fatal(err)
	}
	if got.Min != 9 || got.Max != 43 || got.Average != 26 {
		t.Errorf("doubled = %+v, want 9 to 43, average 26", got)
	}
	if e[0].Count != 1 {
		t.Error("Doubled changed the expression it was given")
	}
}
