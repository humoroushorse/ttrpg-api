package dice

import (
	"errors"
	"testing"
)

func fixed(rolls ...int) func(int) int {
	i := 0
	return func(int) int {
		n := rolls[i%len(rolls)]
		i++
		return n
	}
}

func TestParse(t *testing.T) {
	cases := map[string]string{
		"1d8 + 3d10 + 4": "1d8 + 3d10 + 4",
		"1d8 3d10 4":     "1d8 + 3d10 + 4",
		"d20-1":          "1d20 - 1",
		"  2D6+ 3 ":      "2d6 + 3",
		"-1d4 + 2":       "-1d4 + 2",
		"1d20 − 2":       "1d20 - 2",
	}
	for in, want := range cases {
		e, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if got := e.String(); got != want {
			t.Errorf("Parse(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, in := range []string{"", "4", "1d1", "1d101", "101d6", "1d6 * 2", "1d", "1d6 +", "0d6",
		"1d2 1d2 1d2 1d2 1d2 1d2 1d2 1d2 1d2 1d2 1d2", "1d6 + 1001", "60d6 + 41d6", "1d6 + 99999", "12345d6"} {
		_, err := Parse(in)
		var mistake *Error
		if !errors.As(err, &mistake) {
			t.Errorf("Parse(%q) = %v, want a dice.Error", in, err)
		}
	}
}

func TestRoll(t *testing.T) {
	e, _ := Parse("1d8 + 3d10 + 4 - 1d4")
	out, total, err := Roll(e, Normal, fixed(5, 2, 9, 7, 3))
	if err != nil {
		t.Fatal(err)
	}
	if total != 5+2+9+7+4-3 {
		t.Errorf("total = %d", total)
	}
	if len(out[1].Rolls) != 3 || out[1].Rolls[2] != 7 {
		t.Errorf("3d10 rolls = %v", out[1].Rolls)
	}
}

func TestAdvantage(t *testing.T) {
	e, _ := Parse("1d20 + 5")
	out, total, _ := Roll(e, Advantage, fixed(4, 17))
	if total != 22 || *out[0].Kept != 1 {
		t.Errorf("advantage: total %d, kept %d", total, *out[0].Kept)
	}
	out, total, _ = Roll(e, Disadvantage, fixed(4, 17))
	if total != 9 || *out[0].Kept != 0 {
		t.Errorf("disadvantage: total %d, kept %d", total, *out[0].Kept)
	}
	two, _ := Parse("2d20")
	if _, _, err := Roll(two, Advantage, fixed(1)); err == nil {
		t.Error("advantage on 2d20 should be refused")
	}
}
