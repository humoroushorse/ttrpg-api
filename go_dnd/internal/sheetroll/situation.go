package sheetroll

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheet"
)

// The situation's rows are the sheet's (sheet.Bonus, sheet.ModeSource): the sheet lists on each stat the ones that
// apply to its roll, and a roll adds them.
type (
	Bonus      = sheet.Bonus
	ModeSource = sheet.ModeSource
)

// What a bonus does to whether it's added.
const (
	ApplyAlways  = sheet.ApplyAlways
	ApplyOffered = sheet.ApplyOffered
)

// applied is what the situation did to a roll, for its card and for the effects it spent.
type applied struct {
	terms   dice.Expression
	skipped []string
	spent   []uuid.UUID
	used    map[string]bool
	// offered bonuses that apply but weren't used (a Bardic Inspiration die): what a preview lists as optional
	optional []Bonus
}

// bonuses adds the stat's rows; critical doubles a damage bonus's dice.
func bonuses(rows []Bonus, r Request) (applied, error) {
	out := applied{used: map[string]bool{}}
	for _, b := range rows {
		if b.Apply == ApplyOffered && !slices.Contains(r.Use, b.Key) {
			out.optional = append(out.optional, b)
			continue
		}
		out.used[b.Key] = true
		if slices.Contains(r.Skip, b.Key) && (!b.Harmful || r.DM) {
			out.skipped = append(out.skipped, b.Label)
			continue
		}
		term, err := BonusTerm(b, r.Kind == KindDamage && r.Critical)
		if err != nil {
			return out, err
		}
		out.terms = append(out.terms, term)
		if b.Once && b.EffectID != nil {
			out.spent = append(out.spent, *b.EffectID)
		}
	}
	return out, nil
}

// BonusTerm is a bonus as its roll's term, its dice doubled on a critical hit.
func BonusTerm(b Bonus, critical bool) (dice.Term, error) {
	if b.Die == "" {
		n := number(b.Amount, b.Label)
		if len(n) == 0 {
			return dice.Term{}, fmt.Errorf("sheetroll: bonus %s is 0", b.Key)
		}
		return n[0], nil
	}
	sign, die := 1, b.Die
	if strings.HasPrefix(die, "-") {
		sign, die = -1, die[1:]
	}
	var count, sides int
	if _, err := fmt.Sscanf(die, "%dd%d", &count, &sides); err != nil {
		return dice.Term{}, fmt.Errorf("sheetroll: bonus %s has die %q", b.Key, b.Die)
	}
	if critical {
		count *= 2
	}
	return dice.Term{Sign: sign, Count: count, Sides: sides, Label: label(b.Label)}, nil
}

// mode is the d20's: the request's (Next roll), the sheet's own sources, the stat's rows; any advantage with any
// disadvantage is a normal roll. reasons say why, for the card. failed is the row that fails the roll outright.
func mode(st sheet.Stat, r Request, used map[string]bool, skipped *[]string) (mode string, reasons []string, failed string) {
	var advantage, disadvantage []string
	add := func(mode, why string) {
		switch mode {
		case dice.Advantage:
			advantage = append(advantage, why)
		case dice.Disadvantage:
			disadvantage = append(disadvantage, why)
		}
	}
	add(r.Mode, "Next roll")
	for _, why := range st.Advantage {
		add(dice.Advantage, why)
	}
	for _, why := range st.Disadvantage {
		add(dice.Disadvantage, why)
	}
	for _, m := range st.Modes {
		if m.Offered && !slices.Contains(r.Use, m.Key) {
			continue
		}
		used[m.Key] = true
		if slices.Contains(r.Skip, m.Key) && (!m.Harmful || m.Situational || r.DM) {
			*skipped = append(*skipped, m.Label)
			continue
		}
		if m.Mode == sheet.ModeFail {
			failed = m.Label
			continue
		}
		add(m.Mode, m.Label)
	}
	switch {
	case len(advantage) > 0 && len(disadvantage) > 0:
		return dice.Normal, []string{"Advantage and disadvantage cancel out: " +
			strings.Join(append(advantage, disadvantage...), ", ")}, failed
	case len(advantage) > 0:
		return dice.Advantage, []string{"Advantage: " + strings.Join(advantage, ", ")}, failed
	case len(disadvantage) > 0:
		return dice.Disadvantage, []string{"Disadvantage: " + strings.Join(disadvantage, ", ")}, failed
	}
	return dice.Normal, nil, failed
}
