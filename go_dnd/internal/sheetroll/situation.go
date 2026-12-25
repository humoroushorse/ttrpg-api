package sheetroll

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheet"
)

// What a bonus does to whether it's added.
const (
	ApplyAlways  = "always"
	ApplyOffered = "offered"
)

// Bonus is a die or an amount the roll adds or takes away from what's on the character: Bless, Bane, a Bardic
// Inspiration die. Key names it in a request's use and skip.
type Bonus struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// "1d4", "-1d4"; or Amount
	Die    string `json:"die,omitempty"`
	Amount int    `json:"amount,omitempty"`
	// the roll targets it applies to: attack, damage, saving_throw[:ability], ability_check[:ability or skill]
	On []string `json:"on"`
	// always: added by itself; offered: only when the request uses it
	Apply string `json:"apply"`
	// the effect ends after the roll that uses it (EffectID)
	Once     bool       `json:"once,omitempty"`
	EffectID *uuid.UUID `json:"effect_id,omitempty"`
	// Always on: the character's own switch (always:<spell id>), not an effect
	Kept bool `json:"kept,omitempty"`
}

// Harmful bonuses take away: a player can't skip them, a DM can.
func (b Bonus) Harmful() bool { return b.Amount < 0 || strings.HasPrefix(b.Die, "-") }

// ModeSource is something that gives a d20 advantage or disadvantage (a condition, exhaustion).
type ModeSource struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// advantage or disadvantage
	Mode    string   `json:"mode"`
	On      []string `json:"on"`
	Offered bool     `json:"offered,omitempty"`
	// it depends on what the sheet can't see (Frightened: its source in sight): on, and anyone may skip it
	Situational bool `json:"situational,omitempty"`
}

// Harmful: disadvantage.
func (m ModeSource) Harmful() bool { return m.Mode == dice.Disadvantage }

// Skippable by this roller: what helps, what depends on the situation, and anything for a DM.
func (m ModeSource) Skippable(dm bool) bool { return !m.Harmful() || m.Situational || dm }

// Skippable by this roller: what helps, and anything for a DM.
func (b Bonus) Skippable(dm bool) bool { return !b.Harmful() || dm }

// Situation is what's on the character as it rolls, beside its sheet: its effects' bonuses, its conditions, its
// exhaustion, and the edition whose exhaustion rules apply.
type Situation struct {
	Bonuses    []Bonus      `json:"bonuses"`
	Modes      []ModeSource `json:"modes"`
	Exhaustion int          `json:"exhaustion"`
	Edition    int          `json:"edition"`
}

// targets are what a request's roll is, as atoms name rolls.
func targets(s sheet.Sheet, r Request) []string {
	switch r.Kind {
	case KindAttack:
		out := []string{"attack"}
		if a, err := findAttack(s, r.Attack); err == nil {
			out = append(out, "attack."+a.Kind)
		}
		return out
	case KindDamage:
		return []string{"damage"}
	case KindSave:
		return []string{"saving_throw", "saving_throw:" + r.Ability}
	case KindCheck:
		return []string{"ability_check", "ability_check:" + r.Ability}
	case KindSkill:
		return []string{"ability_check", "ability_check:" + sheet.SkillAbility[r.Skill], "ability_check:" + r.Skill}
	case KindInitiative:
		return []string{"initiative", "ability_check", "ability_check:dex"}
	}
	return nil
}

func applies(on, to []string) bool {
	return slices.ContainsFunc(on, func(o string) bool { return slices.Contains(to, o) })
}

// applied is what the situation did to a roll, for its card and for the effects it spent.
type applied struct {
	terms   dice.Expression
	skipped []string
	spent   []uuid.UUID
	used    map[string]bool
	// offered bonuses that apply but weren't used (a Bardic Inspiration die): what a preview lists as optional
	optional []Bonus
}

// bonuses adds the situation's bonuses that apply to the roll; critical doubles a damage bonus's dice.
func (sit Situation) bonuses(to []string, r Request) (applied, error) {
	out := applied{used: map[string]bool{}}
	for _, b := range sit.Bonuses {
		if !applies(b.On, to) {
			continue
		}
		if b.Apply == ApplyOffered && !slices.Contains(r.Use, b.Key) {
			out.optional = append(out.optional, b)
			continue
		}
		out.used[b.Key] = true
		if slices.Contains(r.Skip, b.Key) && b.Skippable(r.DM) {
			out.skipped = append(out.skipped, b.Label)
			continue
		}
		term, err := bonusTerm(b, r.Kind == KindDamage && r.Critical)
		if err != nil {
			return out, err
		}
		out.terms = append(out.terms, term)
		if b.Once && b.EffectID != nil {
			out.spent = append(out.spent, *b.EffectID)
		}
	}
	if r.Kind != KindDamage && sit.Edition == 2024 && sit.Exhaustion > 0 {
		// 2024: each level of exhaustion takes 2 from every d20 test
		if slices.Contains(r.Skip, "exhaustion") && r.DM {
			out.skipped = append(out.skipped, "Exhaustion")
		} else {
			out.terms = append(out.terms, number(-2*sit.Exhaustion, "Exhaustion")...)
		}
	}
	return out, nil
}

func bonusTerm(b Bonus, critical bool) (dice.Term, error) {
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

// mode is the d20's: the request's (Next roll), the sheet's own sources, the situation's; any advantage with any
// disadvantage is a normal roll. reasons say why, for the card.
func (sit Situation) mode(st sheet.Stat, to []string, r Request, used map[string]bool, skipped *[]string) (string, []string) {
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
	for _, m := range sit.Modes {
		if !applies(m.On, to) || m.Offered && !slices.Contains(r.Use, m.Key) {
			continue
		}
		used[m.Key] = true
		if slices.Contains(r.Skip, m.Key) && m.Skippable(r.DM) {
			*skipped = append(*skipped, m.Label)
			continue
		}
		add(m.Mode, m.Label)
	}
	if sit.exhaustion2014(to) {
		if slices.Contains(r.Skip, "exhaustion") && r.DM {
			*skipped = append(*skipped, "Exhaustion")
		} else {
			add(dice.Disadvantage, "Exhaustion")
		}
	}
	switch {
	case len(advantage) > 0 && len(disadvantage) > 0:
		return dice.Normal, []string{"Advantage and disadvantage cancel out: " +
			strings.Join(append(advantage, disadvantage...), ", ")}
	case len(advantage) > 0:
		return dice.Advantage, []string{"Advantage: " + strings.Join(advantage, ", ")}
	case len(disadvantage) > 0:
		return dice.Disadvantage, []string{"Disadvantage: " + strings.Join(disadvantage, ", ")}
	}
	return dice.Normal, nil
}

// exhaustion2014: 2014 exhaustion gives this roll disadvantage (ability checks from level 1, attacks and saves from
// level 3).
func (sit Situation) exhaustion2014(to []string) bool {
	if sit.Edition != 2014 || sit.Exhaustion == 0 {
		return false
	}
	return slices.Contains(to, "ability_check") ||
		sit.Exhaustion >= 3 && (slices.Contains(to, "attack") || slices.Contains(to, "saving_throw"))
}
