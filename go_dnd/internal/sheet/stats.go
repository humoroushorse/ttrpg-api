package sheet

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The numbers a sheet shows on its front: initiative, armor class, hit points, speed and senses.

func (c *computer) initiative() {
	st := Stat{}
	st.add("Dex modifier", "base", c.abilityMod("dex"), "")
	proficient := false
	for _, e := range c.effects(false, "initiative_bonus") {
		n, note := c.amount(e.Effect, c.level)
		st.add(e.src.label, "add", n, note)
		proficient = proficient || e.Proficient
	}
	if !proficient { // Initiative is a Dexterity check: Jack of All Trades counts unless a bonus is proficiency (Alert)
		c.halfProficiency(&st)
	}
	c.rollModifiers(&st, "initiative", "ability_check", "ability_check:dex")
	c.applyModifiers(&st, "initiative")
	c.sheet.Initiative = st
}

type acBase struct {
	source  string
	value   int
	dex     int // the Dex part, already capped
	note    string
	ability string // another ability's modifier added (Unarmored Defense: con, wis)
	mod     int
}

func (c *computer) armorClass() {
	dex := c.abilityMod("dex")
	candidates := []acBase{{source: "Unarmored", value: 10, dex: dex}}
	var inactive []Contribution
	armorWorn, shields := 0, 0
	st := Stat{}
	for _, it := range c.items {
		isShield := it.Subcategory == "Shield"
		for _, e := range it.Effects {
			switch {
			case e.Type == "ac_set" && e.Value != nil && !isShield:
				b := acBase{source: it.Name, value: *e.Value}
				if e.AddDex != nil && *e.AddDex {
					b.dex = dex
					if e.DexCap != nil && dex > *e.DexCap {
						b.dex, b.note = *e.DexCap, fmt.Sprintf("Dex capped at %+d", *e.DexCap)
					}
				}
				if it.Equipped {
					candidates = append(candidates, b)
					armorWorn++
				} else {
					inactive = append(inactive, Contribution{Source: it.Name, Op: "base", Value: b.value + b.dex, Note: "not worn"})
				}
			case e.Type == "ac_bonus" && e.Amount != nil:
				if it.Equipped {
					shields++
					if shields == 1 || !isShield {
						st.Contributions = append(st.Contributions, Contribution{Source: it.Name, Op: "add", Value: *e.Amount})
					} else {
						inactive = append(inactive, Contribution{Source: it.Name, Op: "add", Value: *e.Amount, Note: "one shield at a time"})
					}
				} else {
					inactive = append(inactive, Contribution{Source: it.Name, Op: "add", Value: *e.Amount, Note: "not equipped"})
				}
			}
		}
	}
	for _, e := range c.effects(false, "ac_bonus") {
		if e.Amount == nil {
			continue
		}
		if ok, why := c.wears(e.While); !ok {
			inactive = append(inactive, Contribution{Source: e.src.label, Op: "add", Value: *e.Amount, Note: why})
			continue
		}
		st.Contributions = append(st.Contributions, Contribution{Source: e.src.label, Op: "add", Value: *e.Amount})
	}
	var featureBases []acBase // Unarmored Defense and the like
	for _, e := range c.effects(false, "ac_set") {
		if e.Value == nil {
			continue
		}
		b := acBase{source: e.src.label, value: *e.Value}
		if e.AddDex != nil && *e.AddDex {
			b.dex = dex
			if e.DexCap != nil && dex > *e.DexCap {
				b.dex, b.note = *e.DexCap, fmt.Sprintf("Dex capped at %+d", *e.DexCap)
			}
		}
		if e.Ability != "" {
			b.ability, b.mod = e.Ability, c.abilityMod(e.Ability)
		}
		if ok, why := c.wears(e.While); !ok {
			inactive = append(inactive, Contribution{Source: b.source, Op: "base", Value: b.value + b.dex + b.mod, Note: why})
			continue
		}
		featureBases = append(featureBases, b)
	}
	if armorWorn > 0 {
		candidates = candidates[1:] // wearing armor rules out the unarmored base
		inactive = append(inactive, Contribution{Source: "Unarmored", Op: "base", Value: 10 + dex, Note: "wearing armor"})
	}
	candidates = append(candidates, featureBases...)
	for _, m := range c.modifiersFor("ac") {
		if m.Op != "base" {
			continue
		}
		if n, ok := number(m.Value); ok {
			candidates = append(candidates, acBase{source: modifierSource(m), value: n})
			continue
		}
		var f struct {
			Value  int  `json:"value"`
			AddDex bool `json:"add_dex"`
			DexCap *int `json:"dex_cap"`
		}
		if json.Unmarshal(m.Value, &f) == nil {
			b := acBase{source: modifierSource(m), value: f.Value}
			if f.AddDex {
				b.dex = dex
				if f.DexCap != nil && dex > *f.DexCap {
					b.dex = *f.DexCap
				}
			}
			candidates = append(candidates, b)
		}
	}
	total := func(b acBase) int { return b.value + b.dex + b.mod }
	best := 0
	for i, b := range candidates {
		if total(b) > total(candidates[best]) {
			best = i
		}
	}
	for i, b := range candidates {
		if i != best {
			inactive = append(inactive, Contribution{Source: b.source, Op: "base", Value: total(b), Note: "lower than " + candidates[best].source})
		}
	}
	chosen := candidates[best]
	adds := st.Contributions
	st = Stat{}
	st.add(chosen.source, "base", chosen.value, "")
	if chosen.dex != 0 || chosen.note != "" {
		st.add("Dex modifier", "add", chosen.dex, chosen.note)
	}
	if chosen.ability != "" {
		st.add(abilityLabel(chosen.ability), "add", chosen.mod, "")
	}
	for _, a := range adds {
		st.add(a.Source, "add", a.Value, a.Note)
	}
	st.Inactive = inactive
	c.applyModifiers(&st, "ac") // a base modifier was a candidate above; set, add and min here
	st.Roll, st.Advantage, st.Disadvantage = "", nil, nil
	c.sheet.ArmorClass = st
	if armorWorn > 1 {
		c.warn("armor.two", "more than one suit of armor is equipped; the best one counts")
	}
	if shields > 1 {
		c.warn("armor.shields", "more than one shield is equipped; one counts")
	}
}

func (c *computer) hitPoints() {
	hp := &c.sheet.HitPoints
	cls := c.s.Class
	if cls == nil || cls.HitDieSize == 0 {
		hp.Max = Stat{Contributions: []Contribution{}}
		return
	}
	die := cls.HitDieSize
	planned := map[int]Level{}
	for _, l := range c.s.Levels {
		planned[l.Level] = l
	}
	st := Stat{}
	counted := 0
	for lv := 1; lv <= c.level; lv++ {
		l, ok := planned[lv]
		if !ok {
			continue
		}
		counted++
		switch {
		case lv == 1:
			st.add(fmt.Sprintf("Level 1 %s (max d%d)", cls.Name, die), "base", die, "")
		case l.HPMethod == "average" || l.HPValue == nil:
			st.add(fmt.Sprintf("Level %d (average d%d)", lv, die), "add", die/2+1, "")
		default:
			value := min(max(*l.HPValue, 1), die)
			note := ""
			if value != *l.HPValue {
				note = fmt.Sprintf("%d is outside 1-%d", *l.HPValue, die)
			}
			st.add(fmt.Sprintf("Level %d (%s d%d)", lv, l.HPMethod, die), "add", value, note)
		}
	}
	if counted > 0 {
		st.add(fmt.Sprintf("Con modifier × %d", counted), "add", c.abilityMod("con")*counted, signed(c.abilityMod("con"))+" per level")
	}
	for _, e := range c.effects(false, "hp_bonus") {
		n, note := c.amount(e.Effect, counted)
		st.add(e.src.label, "add", n, note)
	}
	for _, m := range c.modifiersFor("hp:per_level") {
		if n, ok := number(m.Value); ok && m.Op == "add" {
			st.add(modifierSource(m)+fmt.Sprintf(" × %d", counted), "add", n*counted, "")
		}
	}
	c.applyModifiers(&st, "hp:max")
	st.Roll, st.Advantage, st.Disadvantage = "", nil, nil
	if st.Value < counted { // at least 1 per level
		st.add("Minimum", "set", counted, "at least 1 HP per level")
	}
	hp.Max = st
	hp.HitDice = fmt.Sprintf("%dd%d", counted, die)
}

// speed: the best base for each kind (the species' walking speed, a Wood Elf's 35), plus increases.
// A speed with neither a value nor an amount equals the walking speed (Athlete's climb speed).
func (c *computer) speed() {
	type base struct {
		source string
		value  int
	}
	bases := map[string][]base{}
	if sp := c.s.Species; sp != nil && sp.Speed > 0 {
		bases["walk"] = []base{{sp.Name, sp.Speed}}
		c.sheet.Size = sp.Size
	} else {
		bases["walk"] = []base{{"Default (no species chosen)", 30}}
	}
	atoms := c.effects(false, "speed")
	for _, e := range atoms {
		if ok, _ := c.wears(e.While); e.Value != nil && ok {
			bases[e.speedKind()] = append(bases[e.speedKind()], base{e.src.label, *e.Value})
		}
	}
	speeds := map[string]Stat{}
	build := func(kind string) Stat {
		st := Stat{}
		list := bases[kind]
		best := 0
		for i, b := range list {
			if b.value > list[best].value {
				best = i
			}
		}
		if len(list) > 0 {
			st.add(list[best].source, "base", list[best].value, "")
			for i, b := range list {
				if i != best {
					st.Inactive = append(st.Inactive, Contribution{Source: b.source, Op: "base", Value: b.value, Note: "lower than " + list[best].source})
				}
			}
		}
		for _, e := range atoms {
			if e.speedKind() != kind || (e.Amount == nil && e.Table == "") {
				continue
			}
			n, note := c.amount(e.Effect, c.level)
			if ok, why := c.wears(e.While); !ok {
				st.Inactive = append(st.Inactive, Contribution{Source: e.src.label, Op: "add", Value: n, Note: why})
			} else if n != 0 {
				st.add(e.src.label, "add", n, note)
			}
		}
		c.applyModifiers(&st, "speed:"+kind)
		st.Roll, st.Advantage, st.Disadvantage = "", nil, nil
		return st
	}
	speeds["walk"] = build("walk")
	for _, e := range atoms {
		if e.speedKind() == "walk" || e.speedKind() == "" {
			continue
		}
		if _, done := speeds[e.speedKind()]; done {
			continue
		}
		if ok, _ := c.wears(e.While); !ok && e.Value == nil && e.Amount == nil && e.Table == "" {
			continue // Roving's climb speed in Heavy armor
		}
		if len(bases[e.speedKind()]) == 0 {
			bases[e.speedKind()] = []base{{e.src.label + " (equal to walking speed)", speeds["walk"].Value}}
		}
		speeds[e.speedKind()] = build(e.speedKind())
	}
	for _, kind := range c.setTargets("speed:") { // a Fly spell as a modifier: speed:fly set 60
		if _, done := speeds[kind]; !done {
			speeds[kind] = build(kind)
		}
	}
	if c.sheet.Size == "" && c.s.Species != nil {
		c.sheet.Size = c.s.Species.Size
	}
	if sp := c.s.Species; sp != nil && strings.Contains(sp.Size, " or ") {
		for _, ch := range c.choices {
			if ch.Kind == "option" && ch.Slot == speciesSlot(sp)+":size" {
				c.sheet.Size = pickValue(ch)
			}
		}
	}
	c.sheet.Speed = speeds
}

// senses: each sense's longest range, from traits, feats and equipped items.
func (c *computer) senses() {
	type sense struct {
		source string
		feet   int
	}
	found := map[string][]sense{}
	var extends []activeEffect // Umbral Sight: 60 feet, or 60 more if you already have it
	for _, e := range c.effects(false, "sense") {
		switch {
		case e.Kind == "":
		case e.Amount != nil:
			extends = append(extends, e)
		case e.Range != nil:
			found[e.Kind] = append(found[e.Kind], sense{e.src.label, *e.Range})
		}
	}
	for _, it := range c.items {
		for _, e := range it.Effects {
			if e.Type == "sense" && e.Range != nil && e.Kind != "" && (it.Equipped || it.Attuned) {
				found[e.Kind] = append(found[e.Kind], sense{it.Name, *e.Range})
			}
		}
	}
	extended := map[string][]activeEffect{}
	for _, e := range extends {
		if len(found[e.Kind]) > 0 {
			extended[e.Kind] = append(extended[e.Kind], e)
		} else if e.Range != nil {
			found[e.Kind] = append(found[e.Kind], sense{e.src.label, *e.Range})
		}
	}
	for _, kind := range c.setTargets("sense:") { // a Darkvision spell as a modifier: sense:darkvision set 150
		if _, ok := found[kind]; !ok {
			found[kind] = nil
		}
	}
	out := map[string]Stat{}
	for kind, list := range found {
		st := Stat{}
		best := 0
		for i, s := range list {
			if s.feet > list[best].feet {
				best = i
			}
		}
		if len(list) > 0 {
			st.add(list[best].source, "base", list[best].feet, "")
		}
		for i, s := range list {
			if i != best {
				st.Inactive = append(st.Inactive, Contribution{Source: s.source, Op: "base", Value: s.feet, Note: "shorter than " + list[best].source})
			}
		}
		for _, e := range extended[kind] {
			st.add(e.src.label, "add", *e.Amount, "")
		}
		c.applyModifiers(&st, "sense:"+kind)
		st.Roll, st.Advantage, st.Disadvantage = "", nil, nil
		out[kind] = st
	}
	c.sheet.Senses = out
}

// setTargets are the kinds a "set" modifier gives under a prefix (speed:fly -> fly).
func (c *computer) setTargets(prefix string) []string {
	var out []string
	for _, m := range c.modifiers {
		if kind, ok := strings.CutPrefix(m.Target, prefix); ok && m.Op == "set" && kind != "" && !slices.Contains(out, kind) {
			out = append(out, kind)
		}
	}
	return out
}
