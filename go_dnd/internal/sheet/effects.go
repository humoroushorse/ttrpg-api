package sheet

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// effectSource is a feat, species trait, or class or subclass feature whose effect atoms apply to
// the character.
type effectSource struct {
	label     string // "Feat: Tough", "Dwarf: Dwarven Toughness", "Monk: Unarmored Defense"
	slot      string // what its choice points' slots start with: feat:tough, class:bard:expertise
	grantedBy string // the choice its picks hang off (the feat's, species' or subclass's); "" for a class feature
	level     int    // the level it was gained at
	effects   []Effect
	slots     []string // per atom: the slot of its pick ("" when it asks for none)
}

// activeEffect is an atom that applies at this level, with where it comes from.
type activeEffect struct {
	Effect
	src *effectSource
}

// valueKey is the field of a choice's value that holds the pick.
var valueKey = map[string]string{"skill": "skill", "expertise": "skill", "tool": "tool", "language": "language",
	"saving_throw": "ability", "resistance": "damage_type", "option": "option", "spellcasting_ability": "ability",
	"equipment_option": "option"}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(s string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// pickValue reads a choice's pick: {"skill": "arcana"} -> arcana.
func pickValue(ch Choice) string {
	var v map[string]any
	_ = json.Unmarshal(ch.Value, &v)
	s, _ := v[valueKey[ch.Kind]].(string)
	return s
}

func (c *computer) choiceOfKind(kind string) string {
	for _, ch := range c.choices {
		if ch.Kind == kind {
			return ch.ID
		}
	}
	return ""
}

var featOption = regexp.MustCompile(`^\s*(.*?)\s*\(([^)]*)\)\s*$`)

// backgroundFeat splits "Magic Initiate (Wizard)" into the feat and its option.
func backgroundFeat(text string) (name, option string) {
	if m := featOption.FindStringSubmatch(text); m != nil {
		return m[1], m[2]
	}
	return strings.TrimSpace(text), ""
}

// slotBase is "<kind>:<slug>": the catalog stores bare slugs (elf), the ETL's files prefixed ones
// (species:elf); both give species:elf.
func slotBase(kind, slug, name string) string {
	if slug = strings.TrimPrefix(slug, kind+":"); slug == "" {
		slug = slugify(name)
	}
	return kind + ":" + slug
}

func speciesSlot(sp *Species) string { return slotBase("species", sp.Slug, sp.Name) }

func classSlot(cls *Class) string { return slotBase("class", cls.Slug, cls.Name) }

func subclassSlot(sub *Subclass) string { return slotBase("subclass", sub.Slug, sub.Name) }

func backgroundSlot(b *Background) string { return slotBase("background", b.Slug, b.Name) }

// collectSources gathers the species traits and feats with effects, the options their choices
// picked (a background's "Magic Initiate (Wizard)" picks Wizard for that feat), and each grant's
// ability increase cap.
func (c *computer) collectSources() {
	c.options = map[string][]string{}
	for _, ch := range c.choices {
		if ch.Kind == "option" && ch.GrantedBy != "" {
			c.options[ch.GrantedBy] = append(c.options[ch.GrantedBy], pickValue(ch))
		}
	}
	if b := c.s.Background; b != nil {
		if name, option := backgroundFeat(b.Feat); option != "" {
			bg := c.choiceOfKind("background")
			for _, ch := range c.choices {
				if ch.Kind == "feat" && bg != "" && ch.GrantedBy == bg && strings.EqualFold(ch.RefName, name) {
					c.options[ch.ID] = append(c.options[ch.ID], option)
					c.preset[ch.ID] = true
				}
			}
		}
	}
	if sp := c.s.Species; sp != nil {
		id := c.choiceOfKind("species")
		for _, t := range sp.Traits {
			if len(t.Effects) > 0 && max(t.Level, 1) <= c.level {
				c.sources = append(c.sources, effectSource{label: sp.Name + ": " + t.Name,
					slot: speciesSlot(sp) + ":" + slugify(t.Name), grantedBy: id, level: max(t.Level, 1), effects: t.Effects})
			}
		}
	}
	if cls := c.s.Class; cls != nil {
		for _, f := range cls.Features {
			if len(f.Effects) > 0 && f.Level <= c.level {
				c.sources = append(c.sources, effectSource{label: cls.Name + ": " + f.Name,
					slot: classSlot(cls) + ":" + slugify(f.Name), level: f.Level, effects: f.Effects})
			}
		}
	}
	if sub := c.s.Subclass; sub != nil && sub.Level <= c.level {
		id := c.choiceOfKind("subclass")
		for _, f := range sub.Features {
			if len(f.Effects) > 0 && f.Level <= c.level {
				c.sources = append(c.sources, effectSource{label: sub.Name + ": " + f.Name,
					slot: subclassSlot(sub) + ":" + slugify(f.Name), grantedBy: id, level: f.Level, effects: f.Effects})
			}
		}
	}
	for _, f := range c.s.Feats {
		ch, ok := c.active[f.ChoiceID]
		if !ok {
			continue
		}
		c.sources = append(c.sources, effectSource{label: "Feat: " + f.Name, slot: slotBase("feat", f.Slug, f.Name), grantedBy: f.ChoiceID,
			level: ch.Level, effects: f.Effects})
	}
	for i := range c.sources {
		src := &c.sources[i]
		src.slots = atomSlots(src)
		for j, e := range src.effects {
			if e.Type == "ability_score_increase" && e.Choice != nil && e.Max != nil {
				c.asiCap[src.grantedBy] = *e.Max
			}
			if e.Type == "option" && src.grantedBy == "" { // a class feature's option (Divine Order)
				for _, ch := range c.choices {
					if ch.Kind == "option" && ch.GrantedBy == "" && ch.Slot == src.slots[j] {
						c.options[optionKey(src)] = append(c.options[optionKey(src)], pickValue(ch))
					}
				}
			}
		}
	}
}

// optionKey is whose options an atom's option is looked up in: the grant's choice (a species' traits
// share one), or a class feature's own slot.
func optionKey(src *effectSource) string {
	if src.grantedBy != "" {
		return src.grantedBy
	}
	return "slot:" + src.slot
}

// atomSlots is the slot of each atom's pick ("" when it asks for none): the source's slot, the atom
// type, the option it belongs to, and a number from the second of a kind on. Numbered over every
// atom, so a level-gated one keeps its slot.
func atomSlots(src *effectSource) []string {
	slots := make([]string, len(src.effects))
	seen := map[string]int{}
	for i, e := range src.effects {
		if e.Choice == nil || pointKinds[e.Type] == nil {
			continue
		}
		key := e.Type
		if e.Option != "" {
			key += ":" + slugify(e.Option)
		}
		seen[key]++
		slots[i] = src.slot + ":" + key
		if seen[key] > 1 {
			slots[i] += fmt.Sprintf(":%d", seen[key])
		}
	}
	return slots
}

// applies is whether an atom counts at this level: it's reached its level and its option is picked.
func (c *computer) applies(e Effect, src *effectSource) bool {
	if e.Level != nil && *e.Level > c.level {
		return false
	}
	return e.Option == "" || slices.Contains(c.options[optionKey(src)], e.Option)
}

// wears reports whether the armor an atom needs is worn (Defense: armored; Unarmored Defense:
// unarmored, no_shield; Fast Movement: no_heavy_armor), and why not.
func (c *computer) wears(on []string) (bool, string) {
	for _, cond := range on {
		switch {
		case cond == "armored" && !c.armored:
			return false, "only while wearing armor"
		case cond == "unarmored" && c.armored:
			return false, "not while wearing armor"
		case cond == "no_shield" && c.shield:
			return false, "not while using a Shield"
		case cond == "no_heavy_armor" && c.heavy:
			return false, "not in Heavy armor"
		}
	}
	return true, ""
}

// gear notes what's worn, for the armor conditions.
func (c *computer) gear() {
	for _, it := range c.items {
		if !it.Equipped {
			continue
		}
		if it.Subcategory == "Shield" {
			c.shield = true
			continue
		}
		for _, e := range it.Effects {
			if e.Type == "ac_set" {
				c.armored = true
				c.heavy = c.heavy || strings.Contains(strings.ToLower(it.Subcategory), "heavy")
			}
		}
	}
}

// tableText is a class table column at this level ("1d8", "+10 ft.", "3").
func (c *computer) tableText(column string) string {
	v, ok := c.sheet.ClassTable[column]
	if !ok {
		return ""
	}
	return fmt.Sprint(v)
}

var leadingInt = regexp.MustCompile(`[-+]?\d+`)

// tableNumber is a class table column's number at this level: "+10 ft." -> 10, "—" -> 0.
func (c *computer) tableNumber(column string) int {
	n := 0
	if m := leadingInt.FindString(c.tableText(column)); m != "" {
		_, _ = fmt.Sscan(m, &n)
	}
	return n
}

// effects are the atoms of these types that apply, fixed ones only (no pick to make) unless picks.
func (c *computer) effects(picks bool, types ...string) []activeEffect {
	var out []activeEffect
	for i := range c.sources {
		src := &c.sources[i]
		for _, e := range src.effects {
			if slices.Contains(types, e.Type) && (picks || e.Choice == nil) && c.applies(e, src) {
				out = append(out, activeEffect{e, src})
			}
		}
	}
	return out
}

// amount is what an atom adds: an ability's modifier (with its minimum), a class table column, or
// its amount, times the level or proficiency bonus when it scales.
func (c *computer) amount(e Effect, levels int) (int, string) {
	switch {
	case e.Ability != "":
		n, note := c.abilityMod(e.Ability), abilityLabel(e.Ability)
		if e.Min != nil && n < *e.Min {
			n, note = *e.Min, note+fmt.Sprintf(", minimum %+d", *e.Min)
		}
		return n, note
	case e.Table != "":
		return c.tableNumber(e.Table), e.Table + " (class table)"
	}
	n := 0
	if e.Amount != nil {
		n = *e.Amount
	}
	switch e.Scale {
	case "level":
		return n * levels, fmt.Sprintf("%+d × %d levels", n, levels)
	case "pb":
		return n * c.pb, "proficiency bonus"
	}
	return n, ""
}

// sourceOf is the effect source a choice's picks hang off.
func (c *computer) sourceOf(grantedBy string) *effectSource {
	for i := range c.sources {
		if c.sources[i].grantedBy == grantedBy {
			return &c.sources[i]
		}
	}
	return nil
}
