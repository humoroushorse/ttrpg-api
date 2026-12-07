package sheet

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// What's wrong with a build, or worth a look: modifiers nothing applies, duplicates, choices left open.

var appliedTargets = []string{"ac", "initiative", "hp.max", "hp.per_level", "save.all", "spell.dc", "spell.attack",
	"attack.melee", "attack.ranged"}

// unappliedModifiers warns about active modifiers the sheet doesn't use yet.
func (c *computer) unappliedModifiers() {
	for _, m := range c.modifiers {
		target := m.Target
		suffix := func(prefix string) string { return strings.TrimPrefix(target, prefix) }
		applied := slices.Contains(appliedTargets, target) ||
			(strings.HasPrefix(target, "ability.") && slices.Contains(Abilities, suffix("ability."))) ||
			(strings.HasPrefix(target, "save.") && slices.Contains(Abilities, suffix("save."))) ||
			(strings.HasPrefix(target, "skill.") && SkillAbility[suffix("skill.")] != "") ||
			(strings.HasPrefix(target, "speed.") && c.sheet.Speed[suffix("speed.")].Contributions != nil) ||
			(strings.HasPrefix(target, "sense.") && c.sheet.Senses[suffix("sense.")].Contributions != nil) ||
			slices.Contains([]string{"passive.perception", "passive.investigation", "passive.insight"}, target)
		opApplied := slices.Contains([]string{"add", "set", "min", "adv", "disadv", "base", "resist", "immune", "vuln"}, m.Op)
		if m.Op == "resist" || m.Op == "immune" || m.Op == "vuln" {
			applied = true
		}
		if !applied || !opApplied {
			c.warn("modifier.unapplied", fmt.Sprintf("%q (%s %s) isn't applied by the sheet yet", m.Label, m.Op, m.Target))
		} else if (m.Op == "add" || m.Op == "set" || m.Op == "min") && target != "ac" {
			if _, ok := number(m.Value); !ok {
				c.warn("modifier.unapplied", fmt.Sprintf("%q: only whole-number values are applied so far", m.Label))
			}
		}
	}
}

func (c *computer) warn(code, message string) {
	c.sheet.Issues = append(c.sheet.Issues, Issue{Severity: "warning", Code: code, Message: message})
}

// warnDuplicate: a proficiency from more than one source. Allowed; the player may change either source.
func (c *computer) warnDuplicate(name string, sources []string) {
	if len(sources) > 1 {
		c.warn("proficiency.duplicate", fmt.Sprintf("Proficient in %s %d times (%s): the extra adds nothing",
			name, len(sources), strings.Join(sources, ", ")))
	}
}

// issues are the choices still to make and the rules the build breaks.
func (c *computer) issues() {
	s := c.s
	if s.Class == nil {
		c.warn("class.missing", "no class: plan level 1")
	}
	for lv := 1; lv <= c.level; lv++ {
		found := false
		for _, l := range s.Levels {
			found = found || l.Level == lv
		}
		if !found {
			c.warn("level.unplanned", fmt.Sprintf("level %d isn't planned yet (current level %d)", lv, c.level))
			break
		}
	}
	if s.Species == nil {
		c.warn("species.missing", "no species chosen")
	}
	if s.Background == nil {
		c.warn("background.missing", "no background chosen")
	}
	if s.SubclassLevel > 0 && c.level >= s.SubclassLevel && (s.Subclass == nil || s.Subclass.Level > c.level) {
		c.warn("subclass.missing", fmt.Sprintf("choose a subclass (at level %d)", s.SubclassLevel))
	}
	if cls := s.Class; cls != nil {
		chosen := 0
		for _, ch := range c.choices {
			if ch.Kind == "skill" && strings.HasPrefix(ch.Slot, "class:") && ch.GrantedBy == "" {
				chosen++
			}
		}
		if chosen < cls.SkillChoose {
			c.warn("class.skills", fmt.Sprintf("%s: choose %d skills (%d chosen)", cls.Name, cls.SkillChoose, chosen))
		} else if chosen > cls.SkillChoose {
			c.warn("class.skills", fmt.Sprintf("%s: %d skills chosen, the class gives %d", cls.Name, chosen, cls.SkillChoose))
		}
		for _, f := range cls.Features {
			if f.Level > c.level || !strings.Contains(strings.ToLower(f.Name), "ability score improvement") {
				continue
			}
			taken := false
			for _, ch := range c.choices {
				taken = taken || isASIAnswer(ch, classSlot(cls), f.Level)
			}
			if !taken {
				c.warn("asi.missing", fmt.Sprintf("level %d: choose an Ability Score Improvement or a feat", f.Level))
			}
		}
	}
	if b := s.Background; b != nil && len(b.Abilities) > 0 {
		total, used := 0, map[string]int{}
		var bgID string
		for _, ch := range s.Choices {
			if ch.Kind == "background" {
				bgID = ch.ID
			}
		}
		for _, ch := range s.Choices {
			if ch.Kind != "asi" || ch.GrantedBy != bgID || bgID == "" {
				continue
			}
			var v struct {
				Increases map[string]int `json:"increases"`
			}
			_ = json.Unmarshal(ch.Value, &v)
			for a, n := range v.Increases {
				total += n
				used[a] += n
				if !slices.Contains(b.Abilities, a) {
					c.warn("background.asi", fmt.Sprintf("%s's ability increases go to %s, not %s", b.Name, strings.Join(b.Abilities, ", "), a))
				}
			}
		}
		switch {
		case total == 0:
			c.warn("background.asi", fmt.Sprintf("%s: choose +2/+1 or +1/+1/+1 across %s", b.Name, strings.Join(b.Abilities, ", ")))
		case total != 3:
			c.warn("background.asi", fmt.Sprintf("%s: the increases add up to +%d, not +3", b.Name, total))
		}
	}
	attuned := 0
	for _, it := range c.items {
		if it.Attuned && it.RequiresAttunement {
			attuned++
		}
	}
	if attuned > 3 {
		c.warn("items.attunement", fmt.Sprintf("%d items attuned; the limit is 3", attuned))
	}
	if _, ok := s.BaseScores["str"]; !ok {
		c.warn("scores.missing", "ability scores aren't set yet")
	}
}
