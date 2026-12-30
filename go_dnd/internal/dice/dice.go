// Package dice reads and rolls dice expressions ("1d20 + @DEX + 1d4[Guidance]", "4d6kh3") for the table's dice
// panel, the campaign log's /r and the game's own rolls. It knows nothing of the table: the caller passes how to roll
// one die, so tests can fix the rolls, and what a reference (@DEX) stands for.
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
	// a term's label: "Guidance", "fire"
	MaxLabel = 40
)

// How a single d20 is rolled.
const (
	Normal       = "normal"
	Advantage    = "advantage"
	Disadvantage = "disadvantage"
)

// Keep rules on dice: keep the highest or the lowest KeepCount.
const (
	KeepHighest = "kh"
	KeepLowest  = "kl"
)

// Term is one part of an expression: dice (Count and Sides, then Rolls once rolled), a number (Value), or a reference
// to the roller's character (Ref, "DEX"; its Value once resolved).
type Term struct {
	Sign  int   `json:"sign"`
	Count int   `json:"count,omitempty"`
	Sides int   `json:"sides,omitempty"`
	Rolls []int `json:"rolls,omitempty"`
	// with advantage or disadvantage, the d20 in Rolls that counted
	Kept *int `json:"kept,omitempty"`
	// keep the highest or lowest KeepCount of the dice; the others are Dropped (indexes in Rolls)
	Keep      string `json:"keep,omitempty"`
	KeepCount int    `json:"keep_count,omitempty"`
	Dropped   []int  `json:"dropped,omitempty"`
	Value     *int   `json:"value,omitempty"`
	Ref       string `json:"ref,omitempty"`
	// a 1d20 typed with adv or dis right after it: rolled twice, the higher or the lower kept
	Mode string `json:"mode,omitempty"`
	// where it came from: typed in brackets ("Guidance"), a reference's ("DEX"), or the game's ("advantage")
	Label      string `json:"label,omitempty"`
	DamageType string `json:"damage_type,omitempty"`
}

// IsDice is false for a number or a reference.
func (t Term) IsDice() bool { return t.Sides > 0 }

// Expression is the terms in the order typed.
type Expression []Term

// Error is a mistake in what was typed, worded for the person who typed it.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func fail(format string, args ...any) error { return &Error{Message: fmt.Sprintf(format, args...)} }

// reader walks the text, matching letters without case and keeping labels as typed.
type reader struct {
	runes []rune
	at    int
}

func (r *reader) done() bool { return r.at >= len(r.runes) }

func (r *reader) is(c rune) bool { return !r.done() && unicode.ToLower(r.runes[r.at]) == c }

func (r *reader) skipSpaces() {
	for !r.done() && unicode.IsSpace(r.runes[r.at]) {
		r.at++
	}
}

func (r *reader) sofar() string { return string(r.runes[:r.at]) }

// number reads up to 4 digits; longer is past every limit, so it reads as one too big.
func (r *reader) number() (int, bool) {
	start := r.at
	for !r.done() && r.runes[r.at] >= '0' && r.runes[r.at] <= '9' {
		r.at++
	}
	if start == r.at {
		return 0, false
	}
	if r.at-start > 4 {
		return MaxConstant + 1, true
	}
	n, _ := strconv.Atoi(string(r.runes[start:r.at]))
	return n, true
}

// label reads "[Guidance]" when the text has one here.
func (r *reader) label() (string, error) {
	start := r.at
	r.skipSpaces()
	if !r.is('[') {
		// the space joins two terms ("2d6 3"), so it stays
		r.at = start
		return "", nil
	}
	end := r.at + 1
	for end < len(r.runes) && r.runes[end] != ']' {
		end++
	}
	if end == len(r.runes) {
		return "", fail("A label in [ ] needs its ]")
	}
	label := strings.TrimSpace(string(r.runes[r.at+1 : end]))
	r.at = end + 1
	if label == "" || len([]rune(label)) > MaxLabel || strings.ContainsAny(label, "[]") {
		return "", fail("A label is 1 to %d characters, in [ ]", MaxLabel)
	}
	return label, nil
}

// Parse reads "1d8 + 3d10 + 4", "d20-1", "2d6 3", "4d6kh3", "1d20 + @DEX" or "2d6[slashing] + 1d8[fire]": terms
// joined by + or -, a space with no sign between two terms being a +, each with an optional label in brackets. A die
// with no count is one; kh and kl keep one unless a number follows.
func Parse(text string) (Expression, error) {
	e, _, err := parse(text, false)
	return e, err
}

// parse reads the expression; with modes, adv and dis (advantage, disadvantage) too: right after a 1d20 they're that
// d20's, anywhere else the roll's (returned, for Roll to give its one d20).
func parse(text string, modes bool) (Expression, string, error) {
	if len(text) > MaxLength {
		return nil, "", fail("At most %d characters", MaxLength)
	}
	r := &reader{runes: []rune(text)}
	var out Expression
	dice := 0
	lineMode := Normal
	// a mode word that isn't a d20's is the roll's; adv and dis together cancel out, which is refused
	setLine := func(mode string) error {
		if lineMode != Normal && lineMode != mode {
			return fail("Advantage and disadvantage cancel out: pick one")
		}
		lineMode = mode
		return nil
	}
	for {
		r.skipSpaces()
		if r.done() {
			break
		}
		if mode := r.modeWord(modes); mode != "" {
			if err := setLine(mode); err != nil {
				return nil, "", err
			}
			continue
		}
		sign := 1
		if r.is('+') || r.is('-') || r.is('−') {
			if !r.is('+') {
				sign = -1
			}
			r.at++
			r.skipSpaces()
		}
		if len(out) == MaxTerms {
			return nil, "", fail("At most %d terms", MaxTerms)
		}
		term, err := r.term(sign, &dice)
		if err != nil {
			return nil, "", err
		}
		if term.Label, err = r.label(); err != nil {
			return nil, "", err
		}
		for mode := r.modeWord(modes); mode != ""; mode = r.modeWord(modes) {
			switch {
			case term.oneD20() && term.Mode != "" && term.Mode != mode:
				return nil, "", fail("Advantage and disadvantage cancel out: pick one")
			case term.oneD20():
				term.Mode = mode
			default:
				if err := setLine(mode); err != nil {
					return nil, "", err
				}
			}
		}
		out = append(out, term)
		if !r.done() && !unicode.IsSpace(r.runes[r.at]) && !r.is('+') && !r.is('-') && !r.is('−') {
			return nil, "", fail("Unexpected %q: use dice (1d8), numbers, @DEX, + and -", string(r.runes[r.at]))
		}
	}
	if dice == 0 {
		return nil, "", fail("Roll at least one die")
	}
	if at := out.AdvantageD20(); lineMode != Normal && at >= 0 && out[at].Mode != "" && out[at].Mode != lineMode {
		return nil, "", fail("Advantage and disadvantage cancel out: pick one")
	}
	return out, lineMode, nil
}

// modeWord reads adv, dis, advantage or disadvantage as a whole word here (after spaces), when modes are read; else
// it leaves the place as it was.
func (r *reader) modeWord(modes bool) string {
	if !modes {
		return ""
	}
	start := r.at
	r.skipSpaces()
	from := r.at
	for !r.done() && unicode.IsLetter(r.runes[r.at]) {
		r.at++
	}
	mode, ok := modeWords[strings.ToLower(string(r.runes[from:r.at]))]
	if !ok || (!r.done() && !unicode.IsSpace(r.runes[r.at]) && !r.is('+') && !r.is('-') && !r.is('−')) {
		r.at = start
		return ""
	}
	return mode
}

// oneD20 is a single d20 with no keep rule: what adv and dis roll twice.
func (t Term) oneD20() bool { return t.Count == 1 && t.Sides == 20 && t.Keep == "" && t.Sign > 0 }

// term reads one die, number or reference.
func (r *reader) term(sign int, dice *int) (Term, error) {
	if r.is('@') {
		r.at++
		start := r.at
		for !r.done() && (unicode.IsLetter(r.runes[r.at]) || r.runes[r.at] == '.') {
			r.at++
		}
		if start == r.at {
			return Term{}, fail("Expected a name after @, like @DEX")
		}
		return Term{Sign: sign, Ref: strings.ToUpper(string(r.runes[start:r.at]))}, nil
	}
	count, hasCount := r.number()
	if !hasCount && !r.is('d') {
		return Term{}, fail("Expected a die (1d8), a number or @DEX after %q", r.sofar())
	}
	if !r.is('d') {
		if count > MaxConstant {
			return Term{}, fail("Numbers go up to %d", MaxConstant)
		}
		return Term{Sign: sign, Value: &count}, nil
	}
	r.at++
	if !hasCount {
		count = 1
	}
	sides, ok := r.number()
	switch {
	case !ok || sides == 0:
		return Term{}, fail("Expected the die's sides after %q", r.sofar())
	case count < 1:
		return Term{}, fail("A die's count is at least 1")
	case sides < MinSides || sides > MaxSides:
		return Term{}, fail("Dice have %d to %d sides", MinSides, MaxSides)
	}
	if *dice += count; count > MaxDice || *dice > MaxDice {
		return Term{}, fail("At most %d dice", MaxDice)
	}
	t := Term{Sign: sign, Count: count, Sides: sides}
	if r.is('k') {
		r.at++
		switch {
		case r.is('h'):
			t.Keep = KeepHighest
		case r.is('l'):
			t.Keep = KeepLowest
		default:
			return Term{}, fail("kh keeps the highest dice and kl the lowest, like 2d20kh1")
		}
		r.at++
		t.KeepCount = 1
		if n, ok := r.number(); ok {
			t.KeepCount = n
		}
		if t.KeepCount < 1 || t.KeepCount > count {
			return Term{}, fail("%dd%d keeps 1 to %d of its dice", count, sides, count)
		}
	}
	return t, nil
}

// String is the expression tidied: "1d8 + 3d10 + 4", "-1d4 + 2", "2d20kh1 + @DEX + 1d4[Guidance]".
func (e Expression) String() string {
	return e.write(false)
}

// Breakdown is a rolled expression with each die and where it came from: "1d20 (17, not 4) advantage + 3 DEX +
// 1d4 (2) Guidance".
func (e Expression) Breakdown() string {
	return e.write(true)
}

func (e Expression) write(rolled bool) string {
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
		switch {
		case t.IsDice():
			fmt.Fprintf(&b, "%dd%d", t.Count, t.Sides)
			if t.Keep != "" && (!rolled || t.Count > 1) {
				fmt.Fprintf(&b, "%s%d", t.Keep, t.KeepCount)
			}
			if t.Mode != "" && !rolled {
				b.WriteString(" " + t.Mode[:3])
			}
			if rolled {
				fmt.Fprintf(&b, " (%s)", t.rollsText())
			}
		case t.Ref != "" && !rolled:
			b.WriteString("@" + t.Ref)
		default:
			b.WriteString(strconv.Itoa(*t.Value))
		}
		switch {
		case t.Label != "" && rolled:
			b.WriteString(" " + t.Label)
		case t.Label != "" && (t.Ref == "" || t.Label != t.Ref):
			b.WriteString("[" + t.Label + "]")
		}
	}
	return b.String()
}

// rollsText: "5, 9, 2"; with dice dropped, "17, not 4".
func (t Term) rollsText() string {
	var kept, dropped []string
	for j, roll := range t.Rolls {
		if t.dropped(j) {
			dropped = append(dropped, strconv.Itoa(roll))
		} else {
			kept = append(kept, strconv.Itoa(roll))
		}
	}
	if len(dropped) == 0 {
		return strings.Join(kept, ", ")
	}
	return strings.Join(kept, ", ") + ", not " + strings.Join(dropped, ", ")
}

func (t Term) dropped(j int) bool {
	for _, d := range t.Dropped {
		if d == j {
			return true
		}
	}
	return false
}

// AdvantageD20 is the index of the roll's one d20 that its advantage or disadvantage rolls twice; other dice may come
// with it (a Guidance d4). -1 when it has no d20, or several (then adv goes right after the one it's for).
func (e Expression) AdvantageD20() int {
	at := -1
	for i, t := range e {
		if t.Sides != 20 {
			continue
		}
		if at >= 0 || !t.oneD20() {
			return -1
		}
		at = i
	}
	return at
}
