// Package sheetroll builds a character's rolls from its sheet: attacks, damage, saves, ability checks and skills.
// Each term is labelled with where it came from (the ability, the proficiency bonus, a feat), so the log's card
// shows the same breakdown the sheet does. The server builds them; a client says only what is rolled.
package sheetroll

import (
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/sheet"
)

// What a roll is.
const (
	KindAttack = "attack"
	KindDamage = "damage"
	KindSave   = "save"
	KindCheck  = "check"
	KindSkill  = "skill"
	// a Dexterity check: conditions and exhaustion count
	KindInitiative = "initiative"
	// a death save: a d20 and what adds to every save; rolled by the table's save.roll, which applies it
	KindDeath = "death"
)

// How a versatile weapon is held for its damage.
const (
	GripOneHanded = "one_handed"
	GripTwoHanded = "two_handed"
)

// Request is what to roll. Attack is the key of one of the sheet's attacks (item:<id>, unarmed); Ability (str to
// cha) a save or a check; Skill (stealth) a skill check.
type Request struct {
	Kind    string `json:"kind"`
	Attack  string `json:"attack,omitempty"`
	Ability string `json:"ability,omitempty"`
	Skill   string `json:"skill,omitempty"`
	Grip    string `json:"grip,omitempty"`
	// damage: one of the attack's types (True Strike: radiant or the weapon's); the weapon's by default
	DamageType string   `json:"damage_type,omitempty"`
	Use        []string `json:"use,omitempty"`
	Skip       []string `json:"skip,omitempty"`
	// set by the server, never the client's say: damage after a natural 20 on the attack (its dice twice), the Next
	// roll pick, and whether the roller is a DM (who may skip what hurts)
	Critical bool   `json:"-"`
	Mode     string `json:"-"`
	DM       bool   `json:"-"`
	// an attack card's damage: AttackName is for the "isn't equipped" error; Variants nil (a card from before keys)
	// means what's Always on now, empty means none
	AttackName string      `json:"-"`
	Variants   []uuid.UUID `json:"-"`
}

// Built is a roll ready to roll.
type Built struct {
	// what the card says it's for: "Longsword attack"
	Purpose    string
	Expression dice.Expression
	// an attack's: what its card's Roll damage rolls
	Damage *DamageOffer
	// the d20's mode after everything, and why ("Disadvantage: Poisoned")
	Mode        string
	ModeReasons []string
	// what the roll left off (Bless skipped), and the effects it used up (a Bardic Inspiration die)
	Skipped []string
	Spent   []uuid.UUID
	// offered bonuses that apply to this roll and weren't used, for a preview
	Optional []Bonus
	// a save that fails without a roll, and why (Paralyzed): nothing is rolled
	AutoFail string
}

// DamageOffer is the damage a to-hit card offers.
type DamageOffer struct {
	// none in a card from before keys
	Key    string `json:"key,omitempty"`
	Attack string `json:"attack"`
	// the Always on spells that changed the to-hit; its damage is rolled with them
	Variants []uuid.UUID `json:"variants,omitempty"`
	// the weapon has a two-handed die: the card offers the grip
	Versatile bool `json:"versatile,omitempty"`
	// the damage types the card offers, the weapon's first (True Strike: and radiant)
	Types []string `json:"types,omitempty"`
}

var abilityNames = map[string]string{"str": "Strength", "dex": "Dexterity", "con": "Constitution",
	"int": "Intelligence", "wis": "Wisdom", "cha": "Charisma"}

// Build makes the roll r asks for from the character's sheet, with the situation's rows the sheet lists on the stat.
func Build(s sheet.Sheet, r Request) (Built, error) {
	b, st, err := base(s, r)
	if err != nil {
		return Built{}, err
	}
	extra, err := bonuses(st.Bonuses, r)
	if err != nil {
		return Built{}, err
	}
	b.Expression = append(b.Expression, extra.terms...)
	b.Skipped, b.Spent, b.Optional = extra.skipped, extra.spent, extra.optional
	b.Mode = dice.Normal
	if r.Kind != KindDamage {
		b.Mode, b.ModeReasons, b.AutoFail = mode(st, r, extra.used, &b.Skipped)
	}
	return b, nil
}

// base is the roll from the sheet alone, and the stat whose rows and advantage sources count.
func base(s sheet.Sheet, r Request) (Built, sheet.Stat, error) {
	none := sheet.Stat{}
	switch r.Kind {
	case KindAttack, KindDamage:
		attack, err := findAttack(s, r.Attack, r.AttackName)
		if err != nil {
			return Built{}, none, err
		}
		if r.Kind == KindAttack {
			return attackRoll(attack), attack.Bonus, nil
		}
		b, err := damageRoll(attack, r.Grip, r.DamageType, r.Critical)
		return b, sheet.Stat{Bonuses: attack.DamageRoll.Bonuses}, err
	case KindSave:
		save, ok := s.SavingThrows[r.Ability]
		if !ok {
			return Built{}, none, httpx.Unprocessable("ability: one of str, dex, con, int, wis, cha")
		}
		return d20Roll(abilityNames[r.Ability]+" save", save.Stat), save.Stat, nil
	case KindCheck:
		ability, ok := s.Abilities[r.Ability]
		if !ok {
			return Built{}, none, httpx.Unprocessable("ability: one of str, dex, con, int, wis, cha")
		}
		return d20Roll(abilityNames[r.Ability]+" check", ability.Check), ability.Check, nil
	case KindSkill:
		skill, ok := s.Skills[r.Skill]
		if !ok {
			return Built{}, none, httpx.Unprocessable("skill: not a skill (stealth, sleight_of_hand, ...)")
		}
		return d20Roll(skillName(r.Skill)+" check", skill.Stat), skill.Stat, nil
	case KindInitiative:
		return d20Roll("Initiative", s.Initiative), s.Initiative, nil
	case KindDeath:
		return d20Roll("Death save", s.DeathSave), s.DeathSave, nil
	}
	return Built{}, none, httpx.Unprocessable("kind: one of attack, damage, save, check, skill, initiative")
}

// findAttack matches the key, then the name (cards from before keys). name is the card's, for the error.
func findAttack(s sheet.Sheet, key, name string) (sheet.Attack, error) {
	for _, a := range s.Attacks {
		if a.Key == key {
			return a, nil
		}
	}
	for _, a := range s.Attacks {
		if a.Name == key {
			return a, nil
		}
	}
	if name != "" {
		return sheet.Attack{}, httpx.Unprocessable("attack: %s isn't equipped now: equip it to roll its damage", name)
	}
	return sheet.Attack{}, httpx.Unprocessable("attack: the sheet has no attack %q (an equipped weapon's item:<id>, or unarmed)", key)
}

func attackRoll(a sheet.Attack) Built {
	b := d20Roll(a.Name+" attack", a.Bonus)
	if a.DamageRoll.Dice != "" || a.DamageRoll.Flat != 0 {
		b.Damage = &DamageOffer{Key: a.Key, Attack: a.Name, Versatile: a.DamageRoll.Versatile != "",
			Variants: a.VariantSpells}
		if len(a.DamageRoll.Types) > 0 {
			b.Damage.Types = append([]string{a.DamageRoll.Type}, a.DamageRoll.Types...)
		}
	}
	return b
}

// d20Roll is a d20 and the stat's bonus, one term per contribution. A stat whose contributions don't add up to its
// value (a set, a minimum) gets one term for the whole bonus, so the total is always the sheet's.
func d20Roll(purpose string, st sheet.Stat) Built {
	out := dice.Expression{{Sign: 1, Count: 1, Sides: 20}}
	sum, additive := 0, true
	for _, c := range st.Contributions {
		if c.Op != "base" && c.Op != "add" {
			additive = false
		}
		sum += c.Value
	}
	if !additive || sum != st.Value {
		return Built{Purpose: purpose, Expression: append(out, number(st.Value, "Bonus")...)}
	}
	for _, c := range st.Contributions {
		out = append(out, number(c.Value, c.Source)...)
	}
	return Built{Purpose: purpose, Expression: out}
}

func damageRoll(a sheet.Attack, grip, damageType string, critical bool) (Built, error) {
	d := a.DamageRoll
	die := d.Dice
	purpose := a.Name + " damage"
	switch {
	case damageType == "" || damageType == d.Type:
		damageType = d.Type
	case slices.Contains(d.Types, damageType):
		purpose += " (" + damageType + ")"
	default:
		return Built{}, httpx.Unprocessable("damage_type: %s deals %s", a.Name, strings.Join(append([]string{d.Type}, d.Types...), " or "))
	}
	switch grip {
	case "", GripOneHanded:
	case GripTwoHanded:
		if d.Versatile == "" {
			return Built{}, httpx.Unprocessable("grip: %s isn't versatile", a.Name)
		}
		die, purpose = d.Versatile, purpose+" (two-handed)"
	default:
		return Built{}, httpx.Unprocessable("grip: one_handed or two_handed")
	}
	if die == "" && d.Flat == 0 {
		return Built{}, httpx.Unprocessable("attack: %s's damage isn't dice the sheet can read (%s)", a.Name, a.Damage)
	}
	var out dice.Expression
	if die != "" {
		var count, sides int
		if _, err := fmt.Sscanf(die, "%dd%d", &count, &sides); err != nil {
			return Built{}, httpx.Unprocessable("attack: %s's damage die %q isn't one the sheet can read", a.Name, die)
		}
		if critical {
			// a critical hit rolls the damage dice twice; the modifiers once
			count *= 2
		}
		out = append(out, dice.Term{Sign: 1, Count: count, Sides: sides, Label: label(damageType)})
	} else {
		out = append(out, number(d.Flat, damageType)...)
	}
	out = append(out, number(d.Bonus, strings.ToUpper(d.Ability))...)
	for i := range out {
		out[i].DamageType = damageType
	}
	for _, x := range d.Extra {
		var count, sides int
		if _, err := fmt.Sscanf(x.Dice, "%dd%d", &count, &sides); err != nil {
			return Built{}, httpx.Unprocessable("attack: %s's extra die %q isn't one the sheet can read", a.Name, x.Dice)
		}
		if critical {
			count *= 2
		}
		out = append(out, dice.Term{Sign: 1, Count: count, Sides: sides, Label: label(x.Type + " (" + x.Source + ")"),
			DamageType: x.Type})
	}
	if critical {
		purpose += ", critical hit"
	}
	return Built{Purpose: purpose, Expression: out}, nil
}

// number is a labelled number term; none for 0, and a minus sign for less.
func number(n int, source string) dice.Expression {
	if n == 0 {
		return nil
	}
	sign, value := 1, n
	if n < 0 {
		sign, value = -1, -n
	}
	return dice.Expression{{Sign: sign, Value: &value, Label: label(source)}}
}

// label fits dice's label limit.
func label(source string) string {
	runes := []rune(strings.TrimSpace(source))
	if len(runes) > dice.MaxLabel {
		return string(runes[:dice.MaxLabel])
	}
	return string(runes)
}

// skillName: sleight_of_hand -> Sleight of Hand.
func skillName(code string) string {
	words := strings.Split(code, "_")
	for i, w := range words {
		if w != "of" && w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}
