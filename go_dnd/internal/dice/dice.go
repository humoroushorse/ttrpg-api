// Package dice reads and rolls dice expressions ("1d8 + 3d10 + 4") for the table's dice panel. It knows nothing of
// the table: the caller passes how to roll one die, so tests can fix the rolls.
package dice

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Limits on one expression.
const (
	MaxLength   = 200
	MaxTerms    = 10
	MaxDice     = 100
	MinSides    = 2
	MaxSides    = 100
	MaxConstant = 1000
)

// How a single d20 is rolled.
const (
	Normal       = "normal"
	Advantage    = "advantage"
	Disadvantage = "disadvantage"
)

// Term is one part of an expression: dice (Count and Sides, then Rolls once rolled) or a number (Value).
type Term struct {
	Sign  int   `json:"sign"`
	Count int   `json:"count,omitempty"`
	Sides int   `json:"sides,omitempty"`
	Rolls []int `json:"rolls,omitempty"`
	// with advantage or disadvantage, the d20 in Rolls that counted
	Kept  *int `json:"kept,omitempty"`
	Value *int `json:"value,omitempty"`
}

// IsDice is false for a number.
func (t Term) IsDice() bool { return t.Sides > 0 }

// Expression is the terms in the order typed.
type Expression []Term

// Error is a mistake in what was typed, worded for the person who typed it.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func fail(format string, args ...any) error { return &Error{Message: fmt.Sprintf(format, args...)} }

// Parse reads "1d8 + 3d10 + 4", "d20-1" or "2d6 3": terms joined by + or -, a space with no sign between two terms
// being a +. A die with no count is one.
func Parse(text string) (Expression, error) {
	if len(text) > MaxLength {
		return nil, fail("At most %d characters", MaxLength)
	}
	runes := []rune(strings.ToLower(text))
	var out Expression
	dice := 0
	at := 0
	skipSpaces := func() {
		for at < len(runes) && unicode.IsSpace(runes[at]) {
			at++
		}
	}
	// a number of up to 4 digits; longer is past every limit, so it reads as one too big
	readNumber := func() (int, bool) {
		start := at
		for at < len(runes) && runes[at] >= '0' && runes[at] <= '9' {
			at++
		}
		if start == at {
			return 0, false
		}
		if at-start > 4 {
			return MaxConstant + 1, true
		}
		n, _ := strconv.Atoi(string(runes[start:at]))
		return n, true
	}
	for {
		skipSpaces()
		if at == len(runes) {
			break
		}
		sign := 1
		if runes[at] == '+' || runes[at] == '-' || runes[at] == '−' {
			if runes[at] != '+' {
				sign = -1
			}
			at++
			skipSpaces()
		}
		if len(out) == MaxTerms {
			return nil, fail("At most %d terms", MaxTerms)
		}
		count, hasCount := readNumber()
		if !hasCount && (at >= len(runes) || runes[at] != 'd') {
			return nil, fail("Expected a die (1d8) or a number after %q", string(runes[:at]))
		}
		if at < len(runes) && runes[at] == 'd' {
			at++
			if !hasCount {
				count = 1
			}
			sides, ok := readNumber()
			if !ok || sides == 0 {
				return nil, fail("Expected the die's sides after %q", string(runes[:at]))
			}
			if count < 1 {
				return nil, fail("A die's count is at least 1")
			}
			if sides < MinSides || sides > MaxSides {
				return nil, fail("Dice have %d to %d sides", MinSides, MaxSides)
			}
			if dice += count; count > MaxDice || dice > MaxDice {
				return nil, fail("At most %d dice", MaxDice)
			}
			out = append(out, Term{Sign: sign, Count: count, Sides: sides})
		} else {
			if count > MaxConstant {
				return nil, fail("Numbers go up to %d", MaxConstant)
			}
			value := count
			out = append(out, Term{Sign: sign, Value: &value})
		}
		if at < len(runes) && !unicode.IsSpace(runes[at]) && runes[at] != '+' && runes[at] != '-' && runes[at] != '−' {
			return nil, fail("Unexpected %q: use dice (1d8), numbers, + and -", string(runes[at]))
		}
	}
	if dice == 0 {
		return nil, fail("Roll at least one die")
	}
	return out, nil
}

// String is the expression tidied: "1d8 + 3d10 + 4", "-1d4 + 2".
func (e Expression) String() string {
	var b strings.Builder
	for i, t := range e {
		switch {
		case i > 0 && t.Sign < 0:
			b.WriteString(" - ")
		case i > 0:
			b.WriteString(" + ")
		case t.Sign < 0:
			b.WriteString("-")
		}
		if t.IsDice() {
			fmt.Fprintf(&b, "%dd%d", t.Count, t.Sides)
		} else {
			b.WriteString(strconv.Itoa(*t.Value))
		}
	}
	return b.String()
}

// SingleD20 is one d20 added, with numbers at most: what advantage and disadvantage apply to.
func (e Expression) SingleD20() bool {
	found := false
	for _, t := range e {
		if !t.IsDice() {
			continue
		}
		if found || t.Count != 1 || t.Sides != 20 || t.Sign < 0 {
			return false
		}
		found = true
	}
	return found
}

// Roll rolls every die with die(sides) and adds it up. With advantage or disadvantage (a single d20 only), the d20
// is rolled twice and the higher or the lower counts.
func Roll(e Expression, mode string, die func(sides int) int) (Expression, int, error) {
	switch mode {
	case "", Normal:
		mode = Normal
	case Advantage, Disadvantage:
		if !e.SingleD20() {
			return nil, 0, fail("Advantage and disadvantage are for a single d20")
		}
	default:
		return nil, 0, fail("mode must be normal, advantage or disadvantage")
	}
	out := make(Expression, len(e))
	total := 0
	for i, t := range e {
		if !t.IsDice() {
			total += t.Sign * *t.Value
			out[i] = t
			continue
		}
		t.Rolls = make([]int, t.Count)
		for j := range t.Rolls {
			t.Rolls[j] = die(t.Sides)
		}
		sum := 0
		for _, n := range t.Rolls {
			sum += n
		}
		if mode != Normal {
			other := die(t.Sides)
			t.Rolls = append(t.Rolls, other)
			kept := 0
			if (mode == Advantage) == (other > t.Rolls[0]) && other != t.Rolls[0] {
				kept, sum = 1, other
			}
			t.Kept = &kept
		}
		total += t.Sign * sum
		out[i] = t
	}
	return out, total, nil
}
