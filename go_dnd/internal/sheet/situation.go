package sheet

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// The situation: what's on the character as it plays (its effects' spells, its conditions and what they imply, its
// exhaustion, dice others gave it, its Always on spells, its own dice). Compute lists each row on every stat it
// applies to; the stat's number leaves them out, and a roll from that stat adds them (sheetroll).

// What a bonus does to whether it's added.
const (
	ApplyAlways  = "always"
	ApplyOffered = "offered"
)

// A mode source's mode: the d20's, or a save that fails without a roll (Paralyzed: Strength and Dexterity).
const (
	ModeAdvantage    = "advantage"
	ModeDisadvantage = "disadvantage"
	ModeFail         = "fail"
)

// Bonus is a die or an amount a roll adds or takes away: Bless, Bane, a Bardic Inspiration die, exhaustion's -2 a
// level. Key names it in a request's use and skip.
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
	// the character's own Always on switch (always:<spell id>), not an effect
	AlwaysOn bool `json:"always_on,omitempty"`
	// it takes away; and whether the viewer may leave it off a roll (a player can't skip what hurts, a DM can)
	Harmful   bool `json:"harmful"`
	Skippable bool `json:"skippable"`
}

// ModeSource is something that gives a d20 advantage or disadvantage, or fails a save outright.
type ModeSource struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// advantage, disadvantage or fail
	Mode    string   `json:"mode"`
	On      []string `json:"on"`
	Offered bool     `json:"offered,omitempty"`
	// it depends on what the sheet can't see (Frightened: its source in sight): on, and anyone may skip it
	Situational bool `json:"situational,omitempty"`
	Harmful     bool `json:"harmful"`
	Skippable   bool `json:"skippable"`
}

// Situation is every row on the character, for the roll strip.
type Situation struct {
	Bonuses []Bonus      `json:"bonuses"`
	Modes   []ModeSource `json:"modes"`
}

// Play is what's on the character as it plays, read by the loader: the viewer's (a DM's effects only DMs see kept
// for a DM), its exhaustion, its effects, and the edition's conditions' atoms by code (poisoned, exhaustion).
type Play struct {
	DM         bool                `json:"dm,omitempty"`
	Exhaustion int                 `json:"exhaustion,omitempty"`
	Effects    []PlayEffect        `json:"effects,omitempty"`
	Conditions map[string][]Effect `json:"conditions,omitempty"`
}

// PlayEffect is one effect on the character: a condition (Condition), a spell's (SpellID and its Atoms), or a die
// another character gave it (Given: the giver's bonuses for the effect's name). Choice is its pick (Guidance's skill).
type PlayEffect struct {
	ID        uuid.UUID    `json:"id"`
	Name      string       `json:"name"`
	Condition string       `json:"condition,omitempty"`
	SpellID   *uuid.UUID   `json:"spell_id,omitempty"`
	Choice    string       `json:"choice,omitempty"`
	Atoms     []Effect     `json:"atoms,omitempty"`
	Given     []GivenBonus `json:"given,omitempty"`
}

// RollTargets are a roll's names as atoms say them, by the stat it's from.
func RollTargets(kind, code string) []string {
	switch kind {
	case "save":
		return []string{"saving_throw", "saving_throw:" + code}
	case "death":
		return []string{"saving_throw"}
	case "check":
		return []string{"ability_check", "ability_check:" + code}
	case "skill":
		return []string{"ability_check", "ability_check:" + SkillAbility[code], "ability_check:" + code}
	case "initiative":
		return []string{"initiative", "ability_check", "ability_check:dex"}
	case "attack":
		return []string{"attack", "attack:" + code}
	case "damage":
		return []string{"damage"}
	}
	return nil
}

func applies(on, to []string) bool {
	return slices.ContainsFunc(on, func(o string) bool { return slices.Contains(to, o) })
}

// situation gathers the rows; attachSituation lists them on the stats once every stat is computed.
func (c *computer) situation() {
	sit := &c.sheet.Situation
	sit.Bonuses, sit.Modes = []Bonus{}, []ModeSource{}
	for _, s := range c.s.AlwaysOn {
		for _, a := range s.Effects {
			if a.Type == "roll_bonus" && (a.Die != "" || a.Amount != nil) {
				// never spent, and a skill pick (Guidance 2024) left out, so it adds to every check
				sit.Bonuses = append(sit.Bonuses, Bonus{Key: "always:" + s.SpellID.String(), Label: s.Name, Die: a.Die,
					Amount: deref(a.Amount), On: a.On, Apply: ApplyAlways, AlwaysOn: true})
			}
		}
	}
	for _, e := range c.effects(false, "roll_bonus") {
		// the character's own dice (an amount is in the stat's number already; another creature's die is Gives)
		if e.Die != "" && e.Holder != "others" {
			apply := e.Apply
			if apply == "" {
				apply = ApplyAlways
			}
			sit.Bonuses = append(sit.Bonuses, Bonus{Key: "feature:" + slugify(e.src.label), Label: e.src.label,
				Die: e.Die, On: e.On, Apply: apply})
		}
	}
	if p := c.s.Play; p != nil {
		c.playRows(p)
	}
	for i := range sit.Bonuses {
		b := &sit.Bonuses[i]
		b.Harmful = b.Amount < 0 || strings.HasPrefix(b.Die, "-")
		// an offered one is used, not skipped
		b.Skippable = (!b.Harmful || c.dm()) && b.Apply != ApplyOffered
	}
	for i := range sit.Modes {
		m := &sit.Modes[i]
		m.Harmful = m.Mode != ModeAdvantage
		m.Skippable = (!m.Harmful || m.Situational || c.dm()) && !m.Offered
	}
}

func (c *computer) dm() bool { return c.s.Play != nil && c.s.Play.DM }

// playRows are the rows of the character's effects and exhaustion.
func (c *computer) playRows(p *Play) {
	sit := &c.sheet.Situation
	// the Always on switch wins over an effect of its spell, then the first caster's
	spellSeen := map[uuid.UUID]bool{}
	for _, s := range c.s.AlwaysOn {
		spellSeen[s.SpellID] = true
	}
	for _, e := range p.Effects {
		switch {
		case e.Condition != "":
			continue // below, with what they imply
		case e.SpellID != nil:
			if spellSeen[*e.SpellID] {
				continue
			}
			spellSeen[*e.SpellID] = true
			for _, a := range e.Atoms {
				if b, ok := effectBonus(e, a); ok {
					sit.Bonuses = append(sit.Bonuses, b)
				}
			}
		default:
			for _, g := range e.Given {
				apply := g.Apply
				if apply == "" {
					apply = ApplyOffered
				}
				id := e.ID
				sit.Bonuses = append(sit.Bonuses, Bonus{Key: "effect:" + e.ID.String(), Label: e.Name, Die: g.Die,
					On: g.On, Apply: apply, Once: g.Limit == "once", EffectID: &id})
			}
		}
	}
	for _, cond := range c.conditions(p) {
		for _, a := range p.Conditions[cond.code] {
			key := "condition:" + cond.code
			switch {
			case a.Type == "roll_modifier" && len(a.Vs) == 0:
				sit.Modes = append(sit.Modes, ModeSource{Key: key, Label: cond.label, Mode: a.Mod, On: a.On,
					Offered: a.Apply == ApplyOffered, Situational: a.Situational})
			case a.Type == "auto_fail_save":
				sit.Modes = append(sit.Modes, ModeSource{Key: key + ":fail", Label: cond.label, Mode: ModeFail, On: a.On})
			}
		}
	}
	exhaustion := fmt.Sprintf("Exhaustion %d", p.Exhaustion)
	for _, a := range c.exhaustionAtoms() {
		switch a.Type {
		case "roll_bonus":
			sit.Bonuses = append(sit.Bonuses, Bonus{Key: "exhaustion", Label: exhaustion, Amount: c.exhaustionAmount(a),
				On: a.On, Apply: ApplyAlways})
		case "roll_modifier":
			// one row a mode, so skipping exhaustion is one switch
			i := slices.IndexFunc(sit.Modes, func(m ModeSource) bool { return m.Key == "exhaustion" && m.Mode == a.Mod })
			if i < 0 {
				sit.Modes = append(sit.Modes, ModeSource{Key: "exhaustion", Label: exhaustion, Mode: a.Mod})
				i = len(sit.Modes) - 1
			}
			sit.Modes[i].On = append(sit.Modes[i].On, a.On...)
		}
	}
}

// activeCondition is a condition on the character, or one a condition it has implies (Incapacitated from Paralyzed).
type activeCondition struct{ code, label string }

// conditions are the character's conditions, then the ones they imply that it doesn't have itself, once each.
func (c *computer) conditions(p *Play) []activeCondition {
	var out []activeCondition
	has := func(code string) bool {
		return slices.ContainsFunc(out, func(a activeCondition) bool { return a.code == code })
	}
	for _, e := range p.Effects {
		if e.Condition != "" && !has(e.Condition) {
			out = append(out, activeCondition{e.Condition, e.Name})
		}
	}
	for i := 0; i < len(out); i++ { // an implied condition's own implies count too
		for _, a := range p.Conditions[out[i].code] {
			if a.Type != "implies" {
				continue
			}
			for _, code := range a.Conditions {
				if !has(code) {
					out = append(out, activeCondition{code, fmt.Sprintf("%s (from %s)", conditionName(code), out[i].label)})
				}
			}
		}
	}
	return out
}

// conditionName is a condition's code as its name: prone → Prone.
func conditionName(code string) string {
	if code == "" {
		return ""
	}
	return strings.ToUpper(code[:1]) + strings.ReplaceAll(code[1:], "_", " ")
}

// exhaustionAtoms are the exhaustion condition's atoms that apply at the character's level of it.
func (c *computer) exhaustionAtoms() []Effect {
	p := c.s.Play
	if p == nil || p.Exhaustion <= 0 {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(p.Conditions["exhaustion"]), func(a Effect) bool {
		return a.Level != nil && *a.Level > p.Exhaustion
	})
}

// exhaustionAmount is an atom's amount, times the exhaustion level when it scales with it.
func (c *computer) exhaustionAmount(a Effect) int {
	n := deref(a.Amount)
	if a.Scale == "exhaustion" {
		n *= c.s.Play.Exhaustion
	}
	return n
}

// effectBonus is a spell effect's roll_bonus atom as a row. An atom that asks the caster to pick a skill (Guidance
// 2024) applies to that skill's checks; with none picked, it's offered on any check.
func effectBonus(e PlayEffect, a Effect) (Bonus, bool) {
	if a.Type != "roll_bonus" || (a.Die == "" && a.Amount == nil) {
		return Bonus{}, false
	}
	id := e.ID
	b := Bonus{Key: "effect:" + e.ID.String(), Label: e.Name, Die: a.Die, Amount: deref(a.Amount), On: a.On,
		Apply: a.Apply, Once: a.Limit == "once", EffectID: &id}
	if b.Apply == "" {
		b.Apply = ApplyAlways
	}
	if a.Kind == "skill" && a.Choice != nil {
		if e.Choice != "" {
			b.On = []string{"ability_check:" + e.Choice}
		} else {
			b.Apply = ApplyOffered
		}
	}
	return b, true
}

func deref(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// attachSituation lists each row on the stats it applies to.
func (c *computer) attachSituation() {
	sh := c.sheet
	attach := func(st *Stat, to []string) {
		for _, b := range sh.Situation.Bonuses {
			if applies(b.On, to) {
				st.Bonuses = append(st.Bonuses, b)
			}
		}
		for _, m := range sh.Situation.Modes {
			if applies(m.On, to) {
				st.Modes = append(st.Modes, m)
			}
		}
	}
	for _, a := range Abilities {
		save := sh.SavingThrows[a]
		attach(&save.Stat, RollTargets("save", a))
		sh.SavingThrows[a] = save
		ability := sh.Abilities[a]
		attach(&ability.Check, RollTargets("check", a))
		sh.Abilities[a] = ability
	}
	attach(&sh.DeathSave, RollTargets("death", ""))
	for code, skill := range sh.Skills {
		attach(&skill.Stat, RollTargets("skill", code))
		sh.Skills[code] = skill
	}
	attach(&sh.Initiative, RollTargets("initiative", ""))
	for i := range sh.Attacks {
		a := &sh.Attacks[i]
		attach(&a.Bonus, RollTargets("attack", a.Kind))
		damage := Stat{}
		attach(&damage, RollTargets("damage", ""))
		a.DamageRoll.Bonuses = damage.Bonuses
	}
}

// playSpeeds: exhaustion's speed (2024: -5 feet a level), then the lowest Speed a condition sets that can't
// increase (Grappled: 0), on every speed.
func (c *computer) playSpeeds() {
	p := c.s.Play
	if p == nil {
		return
	}
	lowest, by := -1, ""
	set := func(value int, label string) {
		if lowest < 0 || value < lowest {
			lowest, by = value, label
		}
	}
	for _, a := range c.exhaustionAtoms() {
		switch a.Type {
		case "speed":
			for kind, st := range c.sheet.Speed {
				st.add("Exhaustion", "add", c.exhaustionAmount(a), fmt.Sprintf("level %d", p.Exhaustion))
				c.sheet.Speed[kind] = st
			}
		case "speed_set":
			set(deref(a.Value), "Exhaustion")
		}
	}
	for _, cond := range c.conditions(p) {
		for _, a := range p.Conditions[cond.code] {
			if a.Type == "speed_set" {
				set(deref(a.Value), cond.label)
			}
		}
	}
	for kind, st := range c.sheet.Speed {
		if lowest >= 0 {
			st.add(by, "set", lowest, "can't increase")
		}
		st.Value = max(st.Value, 0)
		c.sheet.Speed[kind] = st
	}
}
