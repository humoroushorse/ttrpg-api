package dice

import (
	"sort"
	"strings"
)

// the most a roll's purpose holds ("Fireball damage"), in characters
const MaxPurpose = 100

// Line is a typed roll split up: "1d20 + @DEX adv # Stealth" is the dice 1d20 + @DEX, rolled with advantage, for
// "Stealth". "1d20 adv + 1d20" has the advantage on its first d20 (Term.Mode), not the roll's.
type Line struct {
	Expression Expression
	Mode       string
	Purpose    string
}

// the words that roll a d20 twice
var modeWords = map[string]string{"adv": Advantage, "advantage": Advantage, "dis": Disadvantage,
	"disadvantage": Disadvantage}

// ParseLine reads a typed roll: the purpose after #, adv or dis (advantage, disadvantage) as words, and the dice.
func ParseLine(text string) (Line, error) {
	var line Line
	if at := strings.IndexRune(text, '#'); at >= 0 {
		line.Purpose = strings.TrimSpace(text[at+1:])
		text = text[:at]
		if len([]rune(line.Purpose)) > MaxPurpose {
			return Line{}, fail("What a roll is for is at most %d characters", MaxPurpose)
		}
	}
	e, mode, err := parse(text, true)
	if err != nil {
		return Line{}, err
	}
	line.Expression, line.Mode = e, mode
	return line, nil
}

// Refs are the references the expression makes ("DEX", "PB"), each once.
func (e Expression) Refs() []string {
	var out []string
	for _, t := range e {
		if t.Ref != "" && !contains(out, t.Ref) {
			out = append(out, t.Ref)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// Resolve fills in each reference's value, labelled with its name unless typed otherwise; value says what a name
// stands for, false for a name it doesn't know.
func (e Expression) Resolve(value func(ref string) (int, bool)) (Expression, error) {
	out := make(Expression, len(e))
	for i, t := range e {
		if t.Ref != "" {
			n, ok := value(t.Ref)
			if !ok {
				return nil, fail("@%s isn't a name the dice know: try @STR, @DEX, @CON, @INT, @WIS, @CHA or @PB", t.Ref)
			}
			t.Value = &n
			if t.Label == "" {
				t.Label = t.Ref
			}
		}
		out[i] = t
	}
	return out, nil
}

// Total is what rolled terms come to, as Roll added them up.
func (e Expression) Total() int {
	total := 0
	for _, t := range e {
		if !t.IsDice() {
			if t.Value != nil {
				total += t.Sign * *t.Value
			}
			continue
		}
		sum := 0
		for j, n := range t.Rolls {
			if !t.dropped(j) {
				sum += n
			}
		}
		total += t.Sign * sum
	}
	return total
}

// Roll rolls every die with die(sides) and adds it up; references must be resolved first. A d20 with its own adv or
// dis, and the roll's one d20 with the roll's mode, is rolled twice and the higher or the lower counts; kh and kl keep
// the highest or lowest of a term's dice. Dropped dice stay in Rolls, named in Dropped.
func Roll(e Expression, mode string, die func(sides int) int) (Expression, int, error) {
	switch mode {
	case "", Normal:
		mode = Normal
	case Advantage, Disadvantage:
		if e.AdvantageD20() < 0 {
			return nil, 0, fail("Advantage and disadvantage need a d20 to roll twice; with several, put adv right after the one it's for")
		}
	default:
		return nil, 0, fail("mode must be normal, advantage or disadvantage")
	}
	out := make(Expression, len(e))
	total := 0
	for i, t := range e {
		if !t.IsDice() {
			if t.Value == nil {
				return nil, 0, fail("@%s has no value here", t.Ref)
			}
			total += t.Sign * *t.Value
			out[i] = t
			continue
		}
		t.Rolls = make([]int, t.Count)
		for j := range t.Rolls {
			t.Rolls[j] = die(t.Sides)
		}
		termMode := t.Mode
		if mode != Normal && i == e.AdvantageD20() {
			if termMode != "" && termMode != mode {
				return nil, 0, fail("Advantage and disadvantage cancel out: pick one")
			}
			termMode = mode
		}
		if termMode != "" {
			t.Mode = termMode
			t.Rolls = append(t.Rolls, die(t.Sides))
			t.Keep, t.KeepCount = KeepHighest, 1
			if termMode == Disadvantage {
				t.Keep = KeepLowest
			}
			if t.Label == "" {
				t.Label = termMode
			}
		}
		t.Dropped = dropped(t.Rolls, t.Keep, t.KeepCount)
		if len(t.Rolls) == 2 && len(t.Dropped) == 1 {
			kept := 1 - t.Dropped[0]
			t.Kept = &kept
		}
		sum := 0
		for j, n := range t.Rolls {
			if !t.dropped(j) {
				sum += n
			}
		}
		total += t.Sign * sum
		out[i] = t
	}
	return out, total, nil
}

// dropped are the indexes of the dice a keep rule leaves out; a tie keeps the earlier die.
func dropped(rolls []int, keep string, count int) []int {
	if keep == "" || count >= len(rolls) {
		return nil
	}
	order := make([]int, len(rolls))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		if keep == KeepHighest {
			return rolls[order[a]] > rolls[order[b]]
		}
		return rolls[order[a]] < rolls[order[b]]
	})
	out := append([]int(nil), order[count:]...)
	sort.Ints(out)
	return out
}
