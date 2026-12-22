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

func TestLabelsKeepAndRefs(t *testing.T) {
	e, err := Parse("2d6[Slashing damage] + 1d8 [fire] + 4d6kh3 + @dex")
	if err != nil {
		t.Fatal(err)
	}
	if got := e.String(); got != "2d6[Slashing damage] + 1d8[fire] + 4d6kh3 + @DEX" {
		t.Errorf("String = %q", got)
	}
	if _, err := e.Resolve(func(string) (int, bool) { return 0, false }); err == nil {
		t.Error("an unknown reference should be refused")
	}
	resolved, _ := e.Resolve(func(ref string) (int, bool) { return 3, ref == "DEX" })
	out, total, err := Roll(resolved, Normal, fixed(1, 2, 5, 6, 1, 4, 2))
	if err != nil {
		t.Fatal(err)
	}
	// 1 + 2, 5, then 6, 1, 4, 2 keeping 6, 4, 2, then 3
	if total != 3+5+12+3 || len(out[2].Dropped) != 1 || out[2].Dropped[0] != 1 || out[3].Label != "DEX" {
		t.Errorf("total %d, dropped %v, label %q", total, out[2].Dropped, out[3].Label)
	}
	if got := out.Breakdown(); got != "2d6 (1, 2) Slashing damage + 1d8 (5) fire + 4d6kh3 (6, 4, 2, not 1) + 3 DEX" {
		t.Errorf("Breakdown = %q", got)
	}
	for _, in := range []string{"1d20[", "1d20[]", "2d6kh3", "2d6kx", "1d20 + @"} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) should be refused", in)
		}
	}
}

func TestParseLine(t *testing.T) {
	line, err := ParseLine("1d20 + 1d4[Guidance] + @DEX adv # Stealth check")
	if err != nil || line.Expression.String() != "1d20 + 1d4[Guidance] + @DEX" || line.Mode != Advantage ||
		line.Purpose != "Stealth check" {
		t.Errorf("ParseLine = %+v, %v", line, err)
	}
	if line, _ := ParseLine("1d4[dis tracted]"); line.Mode != Normal || line.Expression.String() != "1d4[dis tracted]" {
		t.Errorf("a word inside a label isn't a mode: %+v", line)
	}
	for _, in := range []string{"1d20 adv dis", "1d20 adv + 5 dis"} {
		if _, err := ParseLine(in); err == nil {
			t.Errorf("ParseLine(%q): advantage and disadvantage together should be refused", in)
		}
	}
	// adv right after a d20 is that d20's: the second stays one die
	two, err := ParseLine("1d20 adv + 1d20")
	if err != nil || two.Mode != Normal || two.Expression[0].Mode != Advantage || two.Expression[1].Mode != "" {
		t.Fatalf("ParseLine(1d20 adv + 1d20) = %+v, %v", two, err)
	}
	out, total, err := Roll(two.Expression, Normal, fixed(4, 17, 9))
	if err != nil || total != 17+9 || len(out[0].Rolls) != 2 || len(out[1].Rolls) != 1 {
		t.Errorf("rolled %+v = %d, %v", out, total, err)
	}
	// the roll's adv needs one d20 to give it to
	several, _ := ParseLine("1d20 + 1d20 + 2 adv")
	if _, _, err := Roll(several.Expression, several.Mode, fixed(5)); err == nil {
		t.Error("the roll's advantage with two d20s should be refused")
	}
	guided, _ := ParseLine("1d20 + 1d4 adv")
	if out, total, err := Roll(guided.Expression, guided.Mode, fixed(3, 12, 2)); err != nil || total != 14 ||
		len(out[0].Rolls) != 2 || len(out[1].Rolls) != 1 {
		t.Errorf("advantage beside a d4: %+v = %d, %v", out, total, err)
	}
}
