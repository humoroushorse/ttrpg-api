package sheet

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"
)

// Features, and what the character is proficient in.

func (c *computer) features() {
	out := []FeatureRef{}
	if cls := c.s.Class; cls != nil {
		for _, f := range cls.Features {
			if f.Level <= c.level {
				out = append(out, FeatureRef{Name: f.Name, Level: f.Level, Source: cls.Name})
			}
		}
	}
	if sub := c.s.Subclass; sub != nil && sub.Level <= c.level {
		for _, f := range sub.Features {
			if f.Level <= c.level {
				out = append(out, FeatureRef{Name: f.Name, Level: f.Level, Source: sub.Name})
			}
		}
	}
	if sp := c.s.Species; sp != nil {
		for _, t := range sp.Traits {
			if t.Level <= c.level {
				out = append(out, FeatureRef{Name: t.Name, Level: max(t.Level, 1), Source: sp.Name})
			}
		}
	}
	for _, ch := range c.choices {
		if ch.Kind == "feat" && ch.RefName != "" {
			out = append(out, FeatureRef{Name: ch.RefName, Level: ch.Level, Source: "Feat (" + c.choiceSource(ch) + ")"})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Level < out[j].Level })
	c.sheet.Features = out
}

var categoryNames = map[string]string{"light": "Light armor", "medium": "Medium armor", "heavy": "Heavy armor",
	"shield": "Shields", "simple": "Simple weapons", "martial": "Martial weapons", "improvised": "Improvised weapons"}

func categoryName(kind string) string {
	if name, ok := categoryNames[kind]; ok {
		return name
	}
	if base, prop, ok := strings.Cut(kind, ":"); ok {
		return categoryNames[base] + " with the " + strings.ToUpper(prop[:1]) + prop[1:] + " property"
	}
	return kind
}

// namesOr is the categories by name (Light armor, Shields), or the class's text when it has none.
func namesOr(categories, text []string) []string {
	if len(categories) == 0 {
		return text
	}
	out := make([]string, 0, len(categories))
	for _, k := range categories {
		out = append(out, categoryName(k))
	}
	return out
}

// isToolPick: a background's "Choose one kind of Gaming Set" is a pick, not a tool.
func isToolPick(tool string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(tool)), "choose")
}

func (c *computer) proficiencies() {
	p := map[string][]string{"armor": {}, "weapons": {}, "tools": {}, "languages": {}}
	toolNames := map[string]string{}     // lowercased -> as first listed
	toolSources := map[string][]string{} // lowercased -> every source of it, to warn about duplicates
	addTool := func(name, source string) {
		key := strings.ToLower(strings.TrimSpace(name))
		if _, ok := toolNames[key]; !ok {
			toolNames[key] = name
		}
		toolSources[key] = append(toolSources[key], source)
		p["tools"] = append(p["tools"], name)
	}
	if cls := c.s.Class; cls != nil {
		p["armor"] = append(p["armor"], namesOr(cls.ArmorCategories, cls.Armor)...)
		p["weapons"] = append(p["weapons"], namesOr(cls.WeaponCategories, cls.Weapons)...)
		for _, t := range cls.Tools {
			addTool(t, cls.Name)
		}
	}
	if b := c.s.Background; b != nil {
		for _, t := range b.Tools {
			if !isToolPick(t) { // "Choose one kind of Gaming Set" is a choice point
				addTool(t, "Background: "+b.Name)
			}
		}
	}
	for _, e := range c.effects(false, "armor_proficiency", "weapon_proficiency", "tool_proficiency", "language") {
		switch e.Type {
		case "armor_proficiency":
			p["armor"] = append(p["armor"], categoryName(e.Kind)+" ("+e.src.label+")")
		case "weapon_proficiency":
			p["weapons"] = append(p["weapons"], categoryName(e.Kind)+" ("+e.src.label+")")
		case "tool_proficiency":
			addTool(e.Tool, e.src.label)
		case "language":
			p["languages"] = append(p["languages"], e.Language)
		}
	}
	for _, ch := range c.choices {
		s := pickValue(ch)
		switch {
		case s == "":
		case ch.Kind == "tool":
			addTool(s, c.choiceSource(ch))
		case ch.Kind == "language":
			p["languages"] = append(p["languages"], s)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(toolSources)) {
		c.warnDuplicate(toolNames[key], toolSources[key])
	}
	for _, e := range c.effects(false, "resistance", "immunity", "vulnerability") {
		against := e.DamageType
		if against == "" {
			against = e.Condition
		}
		c.sheet.Resistances = append(c.sheet.Resistances, Defense{Type: e.Type, Against: against, Source: e.src.label})
	}
	for _, ch := range c.choices {
		if t := pickValue(ch); ch.Kind == "resistance" && t != "" {
			source := c.choiceSource(ch)
			if src := c.sourceOf(ch.GrantedBy); src != nil {
				source = src.label
			}
			c.sheet.Resistances = append(c.sheet.Resistances, Defense{Type: "resistance", Against: t, Source: source})
		}
	}
	for _, m := range c.modifiers {
		kind := map[string]string{"resist": "resistance", "immune": "immunity", "vuln": "vulnerability"}[m.Op]
		var s string
		if kind != "" && json.Unmarshal(m.Value, &s) == nil && s != "" {
			c.sheet.Resistances = append(c.sheet.Resistances, Defense{Type: kind, Against: s, Source: modifierSource(m)})
		}
	}
	for key, list := range p { // Herbalism Kit from the background and from Warrior of Mercy is one proficiency
		seen := map[string]bool{}
		unique := list[:0]
		for _, item := range list {
			if k := strings.ToLower(strings.TrimSpace(item)); !seen[k] {
				seen[k] = true
				unique = append(unique, item)
			}
		}
		p[key] = unique
	}
	c.sheet.Proficiencies = p
}
