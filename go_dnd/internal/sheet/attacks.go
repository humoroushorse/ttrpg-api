package sheet

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// UnarmedKey is the unarmed strike's attack key.
const UnarmedKey = "unarmed"

// Attack is a weapon attack (or the unarmed strike) with its bonus and damage.
type Attack struct {
	// item:<character_item id> or unarmed; a variant renames the attack, not this
	Key        string   `json:"key"`
	Name       string   `json:"name"`
	Kind       string   `json:"kind"` // melee | ranged
	Ability    string   `json:"ability"`
	Proficient bool     `json:"proficient"`
	Bonus      Stat     `json:"bonus"`
	Damage     string   `json:"damage"`                // "1d8+3 Slashing"
	DamageNote string   `json:"damage_note,omitempty"` // "Monk: Martial Arts die"
	Versatile  string   `json:"versatile,omitempty"`   // two-handed: "1d10+3"
	Range      string   `json:"range,omitempty"`       // "20/60"
	Properties []string `json:"properties"`
	Mastery    string   `json:"mastery,omitempty"`
	// an Always on spell changing it: "True Strike"; Note says what that means for the turn
	Variant string `json:"variant,omitempty"`
	Note    string `json:"note,omitempty"`
	// an attack card's damage is rolled with these, whatever is Always on by then
	VariantSpells []uuid.UUID `json:"variant_spells,omitempty"`
	// the damage as dice, for rolling it (Damage is the same, as text)
	DamageRoll DamageRoll `json:"damage_roll"`
}

// DamageRoll is an attack's damage to roll: the die (or a fixed amount), the ability modifier added, the type,
// and a versatile weapon's two-handed die.
type DamageRoll struct {
	Dice      string `json:"dice,omitempty"` // "1d8"; empty for a fixed amount
	Flat      int    `json:"flat,omitempty"` // a fixed amount (an unarmed strike's 1, a blowgun's 1)
	Bonus     int    `json:"bonus"`
	Ability   string `json:"ability"`
	Type      string `json:"type"` // slashing
	Versatile string `json:"versatile,omitempty"`
	// the types the roller may pick instead of Type (True Strike: radiant), and dice added (its extra radiant)
	Types []string      `json:"types,omitempty"`
	Extra []ExtraDamage `json:"extra,omitempty"`
	// the situation's damage rows (a spell's extra die): added when rolled
	Bonuses []Bonus `json:"bonuses,omitempty"`
}

// ExtraDamage is dice an attack adds to its damage, of their own type (True Strike's 1d6 radiant).
type ExtraDamage struct {
	Dice   string `json:"dice"`
	Type   string `json:"type"`
	Source string `json:"source"`
}

// damageRoll reads a die or a fixed amount ("1d8", "1") with its type.
func damageRoll(die, damageType, ability string, mod int) DamageRoll {
	out := DamageRoll{Bonus: mod, Ability: ability, Type: strings.ToLower(strings.TrimSpace(damageType))}
	if strings.Contains(die, "d") {
		out.Dice = die
	} else {
		_, _ = fmt.Sscan(die, &out.Flat)
	}
	return out
}

var (
	damageText    = regexp.MustCompile(`^\s*(\d+(?:d\d+)?)\s*(.*)$`)          // "1d8 Slashing", "1 Piercing"
	rangeText     = regexp.MustCompile(`(?i)range\s+(\d+/\d+)`)               // "Thrown (Range 20/60)"
	versatileText = regexp.MustCompile(`(?i)versatile\s*\(\s*(\d+d\d+)\s*\)`) // "Versatile (1d10)"
)

// splitProperties splits "Finesse, Light, Thrown (Range 20/60)" at the commas outside parentheses.
func splitProperties(text string) []string {
	out := []string{}
	depth, start := 0, 0
	for i, r := range text {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(text[start:i]))
				start = i + 1
			}
		}
	}
	if last := strings.TrimSpace(text[start:]); last != "" {
		out = append(out, last)
	}
	return out
}

// hasProperty: "Thrown (Range 20/60)" has the Thrown property.
func hasProperty(props []string, name string) bool {
	return slices.ContainsFunc(props, func(p string) bool {
		f := strings.Fields(p)
		return len(f) > 0 && strings.EqualFold(f[0], name)
	})
}

// weaponProficient: the class's or a feat's weapon categories cover the weapon (Monk: martial:light
// covers martial weapons with the Light property).
func weaponProficient(categories []string, subcategory string, props []string) bool {
	simple := strings.HasPrefix(strings.ToLower(subcategory), "simple")
	for _, cat := range categories {
		base, prop, limited := strings.Cut(cat, ":")
		switch {
		case base == "simple" && simple, base == "martial" && !simple && !limited:
			return true
		case base == "martial" && !simple && limited && hasProperty(props, prop):
			return true
		}
	}
	return false
}

func (c *computer) attacks() {
	categories := []string{}
	if cls := c.s.Class; cls != nil {
		categories = append(categories, cls.WeaponCategories...)
	}
	for _, e := range c.effects(false, "weapon_proficiency") {
		categories = append(categories, e.Kind)
	}
	str, dex := c.abilityMod("str"), c.abilityMod("dex")
	// Martial Arts: Dex and the class table's die for unarmed strikes and the atom's Monk weapons
	maDie, maSource, maWeapons := "", "", []WeaponKind(nil)
	for _, e := range c.effects(false, "martial_arts") {
		maDie, maSource, maWeapons = c.tableText(e.Table), e.src.label, e.WeaponKinds
	}
	out := []Attack{}
	unarmed := Attack{Key: UnarmedKey, Name: "Unarmed Strike", Kind: "melee", Ability: "str", Proficient: true, Properties: []string{}}
	if maDie != "" && dex > str {
		unarmed.Ability = "dex"
	}
	unarmedMod := c.abilityMod(unarmed.Ability)
	unarmed.Bonus.add(abilityLabel(unarmed.Ability), "base", unarmedMod, "")
	unarmed.Bonus.add("Proficiency bonus", "add", c.pb, "")
	c.applyModifiers(&unarmed.Bonus, "attack:melee")
	unarmed.Damage = fmt.Sprintf("%d Bludgeoning", max(1+unarmedMod, 0))
	unarmed.DamageRoll = damageRoll("1", "bludgeoning", unarmed.Ability, unarmedMod)
	if maDie != "" {
		unarmed.Damage, unarmed.DamageNote = maDie+signedOrEmpty(unarmedMod)+" Bludgeoning", maSource+" die"
		unarmed.DamageRoll = damageRoll(maDie, "bludgeoning", unarmed.Ability, unarmedMod)
	}
	for _, it := range c.items {
		damage, ok := it.Properties["Damage"]
		if !ok || !it.Equipped || it.Category != "weapon" {
			continue
		}
		props := splitProperties(it.Properties["Properties"])
		a := Attack{Key: "item:" + it.ID.String(), Name: it.Name, Kind: "melee", Ability: "str", Properties: props, Mastery: it.Properties["Mastery"]}
		if strings.Contains(strings.ToLower(it.Subcategory), "ranged") {
			a.Kind, a.Ability = "ranged", "dex"
		}
		monkWeapon := maDie != "" && slices.ContainsFunc(maWeapons, func(w WeaponKind) bool {
			return w.fits(it.Subcategory, props)
		})
		if (hasProperty(props, "finesse") || monkWeapon) && dex > str {
			a.Ability = "dex"
		}
		mod := c.abilityMod(a.Ability)
		a.Bonus.add(abilityLabel(a.Ability), "base", mod, "")
		a.Proficient = weaponProficient(categories, it.Subcategory, props)
		if a.Proficient {
			a.Bonus.add("Proficiency bonus", "add", c.pb, "")
		} else {
			a.Bonus.Inactive = append(a.Bonus.Inactive, Contribution{Source: "Proficiency bonus", Op: "add", Value: c.pb, Note: "not proficient"})
		}
		c.applyModifiers(&a.Bonus, "attack:"+a.Kind)
		if m := damageText.FindStringSubmatch(damage); m != nil {
			die := m[1]
			if monkWeapon && dieAverage(maDie) > dieAverage(die) {
				die, a.DamageNote = maDie, maSource+" die"
			}
			a.Damage = strings.TrimSpace(fmt.Sprintf("%s%s %s", die, signedOrEmpty(mod), m[2]))
			a.DamageRoll = damageRoll(die, m[2], a.Ability, mod)
		} else {
			a.Damage = damage
		}
		for _, p := range props {
			if m := rangeText.FindStringSubmatch(p); m != nil {
				a.Range = m[1]
			}
			if m := versatileText.FindStringSubmatch(p); m != nil {
				a.Versatile = m[1] + signedOrEmpty(mod)
				a.DamageRoll.Versatile = m[1]
			}
		}
		for _, spell := range c.s.AlwaysOn {
			for _, e := range spell.Effects {
				if e.Type == "attack_variant" && variantFits(e, cmp.Or(it.CatalogName, it.Name)) {
					a = c.withVariant(a, spell, e)
				}
			}
		}
		out = append(out, a)
	}
	c.sheet.Attacks = append(out, unarmed)
}

// fits: a weapon of this kind (its subcategory "Simple Melee Weapon", its properties).
func (w WeaponKind) fits(subcategory string, props []string) bool {
	sub := strings.ToLower(subcategory)
	return (w.Category == "" || strings.Contains(sub, w.Category)) && (w.Kind == "" || strings.Contains(sub, w.Kind)) &&
		(w.Property == "" || hasProperty(props, w.Property))
}

// variantFits: an attack_variant with no weapons changes every weapon; else the ones named, as a whole word of the
// catalog's name ("Quarterstaff +1" is a quarterstaff, "Greatclub" isn't a club).
func variantFits(e Effect, weapon string) bool {
	words := func(s string) string {
		return " " + strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }), " ") + " "
	}
	name := words(weapon)
	return len(e.Weapons) == 0 || slices.ContainsFunc(e.Weapons, func(w string) bool {
		return strings.Contains(name, words(w))
	})
}

// withVariant is the attack as an Always on spell changes it: the spellcasting ability for its attack and damage, the
// spell's damage die and extra dice at the character's level, and the damage types it may deal.
func (c *computer) withVariant(a Attack, always AlwaysOnSpell, e Effect) Attack {
	spell := always.Name
	if ability := c.castingAbility(always); e.UseSpellcasting && ability != "" {
		a.Ability = ability
		a.Bonus = Stat{}
		a.Bonus.add(abilityLabel(ability), "base", c.abilityMod(ability), spell)
		if a.Proficient {
			a.Bonus.add("Proficiency bonus", "add", c.pb, "")
		}
		c.applyModifiers(&a.Bonus, "attack:"+a.Kind)
	}
	mod := c.abilityMod(a.Ability)
	d := &a.DamageRoll
	if die := byLevel(e.DamageDie, c.s.Level); die != "" {
		d.Dice, d.Flat, d.Versatile, a.Versatile = die, 0, "", ""
	}
	d.Bonus, d.Ability = mod, a.Ability
	for _, t := range e.DamageTypes {
		if t != d.Type && !slices.Contains(d.Types, t) {
			d.Types = append(d.Types, t)
		}
	}
	if extra := byLevel(e.ExtraDamage, c.s.Level); extra != "" {
		d.Extra = append(d.Extra, ExtraDamage{Dice: extra, Type: e.DamageType, Source: spell})
	}
	a.Damage = describeDamage(*d)
	if d.Versatile != "" {
		a.Versatile = d.Versatile + signedOrEmpty(mod)
	}
	if a.Variant == "" {
		a.Name, a.Variant = fmt.Sprintf("%s (%s)", a.Name, spell), spell
	} else {
		a.Name, a.Variant = strings.TrimSuffix(a.Name, ")")+", "+spell+")", a.Variant+", "+spell
	}
	if !slices.Contains(a.VariantSpells, always.SpellID) {
		a.VariantSpells = append(a.VariantSpells, always.SpellID)
	}
	if e.Action == "action" {
		a.Note = spell + " is your action: one attack, not Extra Attack"
	}
	return a
}

// WithVariants swaps the snapshot's attack_variant atoms for spells' (an attack card's damage keeps its to-hit's
// variants); the other Always on atoms (Guidance) stay.
func (s Snapshot) WithVariants(spells []AlwaysOnSpell) Snapshot {
	isVariant := func(e Effect) bool { return e.Type == "attack_variant" }
	out := s
	out.AlwaysOn = make([]AlwaysOnSpell, 0, len(s.AlwaysOn)+len(spells))
	for _, spell := range s.AlwaysOn {
		spell.Effects = slices.DeleteFunc(slices.Clone(spell.Effects), isVariant)
		out.AlwaysOn = append(out.AlwaysOn, spell)
	}
	for _, spell := range spells {
		variants := slices.DeleteFunc(slices.Clone(spell.Effects), func(e Effect) bool { return !isVariant(e) })
		i := slices.IndexFunc(out.AlwaysOn, func(on AlwaysOnSpell) bool { return on.SpellID == spell.SpellID })
		if i < 0 {
			spell.Effects = variants
			out.AlwaysOn = append(out.AlwaysOn, spell)
			continue
		}
		out.AlwaysOn[i].Effects = append(out.AlwaysOn[i].Effects, variants...)
	}
	return out
}

// castingAbility is the ability the character casts the spell with: a feat's or trait's grant of it (Magic
// Initiate), else its class's, else its best of Int, Wis and Cha.
func (c *computer) castingAbility(spell AlwaysOnSpell) string {
	for _, g := range c.sheet.Spells {
		picked := g.SpellID != "" && g.SpellID == spell.SpellID.String()
		fixed := g.Spell != "" && g.Spell == spell.Slug
		if (picked || fixed) && g.Ability != "" {
			return g.Ability
		}
	}
	if sc := c.sheet.Spellcasting; sc != nil && sc.Ability != "" {
		return sc.Ability
	}
	best := ""
	for _, a := range []string{"int", "wis", "cha"} {
		if best == "" || c.abilityMod(a) > c.abilityMod(best) {
			best = a
		}
	}
	return best
}

// byLevel is the value of the highest level at or below level ({"5": "1d6", "11": "2d6"}); "" below them all.
func byLevel(values map[string]string, level int) string {
	out, at := "", 0
	for key, v := range values {
		var from int
		if _, err := fmt.Sscan(key, &from); err == nil && from <= level && from >= at {
			out, at = v, from
		}
	}
	return out
}

// describeDamage is a damage roll as the sheet says it: "1d8+4 Slashing + 1d6 Radiant".
func describeDamage(d DamageRoll) string {
	die := d.Dice
	if die == "" {
		die = fmt.Sprint(d.Flat)
	}
	out := strings.TrimSpace(fmt.Sprintf("%s%s %s", die, signedOrEmpty(d.Bonus), titleWord(d.Type)))
	for _, x := range d.Extra {
		out += fmt.Sprintf(" + %s %s", x.Dice, titleWord(x.Type))
	}
	return out
}

func titleWord(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// dieAverage: "1d8" -> 4.5, "2d6" -> 7, "1" -> 1.
func dieAverage(die string) float64 {
	var count, faces int
	if _, err := fmt.Sscanf(die, "%dd%d", &count, &faces); err == nil {
		return float64(count) * float64(faces+1) / 2
	}
	_, _ = fmt.Sscan(die, &count)
	return float64(count)
}

func signedOrEmpty(n int) string {
	if n == 0 {
		return ""
	}
	return signed(n)
}
