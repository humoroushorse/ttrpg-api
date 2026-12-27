package sheet

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
)

// Ability scores, saving throws and skills.

func (c *computer) abilities() {
	sh := c.sheet
	sh.Abilities = map[string]Ability{}
	label := methodLabel[c.s.AbilityMethod]
	if label == "" {
		label = "Base score"
	}
	type asi struct {
		source string
		level  int
		amount int
		cap    int
	}
	increases := map[string][]asi{}
	for _, ch := range c.choices {
		if ch.Kind != "asi" {
			continue
		}
		var v struct {
			Increases map[string]int `json:"increases"`
		}
		_ = json.Unmarshal(ch.Value, &v)
		source := fmt.Sprintf("Ability Score Improvement (level %d)", ch.Level)
		if g, ok := c.byID[ch.GrantedBy]; ok && g.RefName != "" {
			source = strings.ToUpper(g.Kind[:1]) + g.Kind[1:] + ": " + g.RefName
		}
		limit := 20
		if n, ok := c.asiCap[ch.GrantedBy]; ok {
			limit = n
		}
		for ability, amount := range v.Increases {
			increases[ability] = append(increases[ability], asi{source, ch.Level, amount, limit})
		}
	}
	for _, e := range c.effects(false, "ability_score_increase") {
		if e.Ability != "" && e.Amount != nil {
			limit := 20
			if e.Max != nil {
				limit = *e.Max
			}
			increases[e.Ability] = append(increases[e.Ability], asi{e.src.label, e.src.level, *e.Amount, limit})
		}
	}
	for _, a := range Abilities {
		st := Stat{}
		base, ok := c.s.BaseScores[a]
		if !ok {
			base = 10
			st.add("Not set yet", "base", base, "")
		} else {
			st.add(label, "base", base, "")
		}
		list := increases[a]
		sort.SliceStable(list, func(i, j int) bool { return list[i].level < list[j].level })
		for _, inc := range list {
			room := max(inc.cap-st.Value, 0)
			switch {
			case room == 0:
				st.Inactive = append(st.Inactive, Contribution{Source: inc.source, Op: "add", Value: inc.amount, Note: fmt.Sprintf("already %d (the cap)", inc.cap)})
			case inc.amount > room:
				st.add(inc.source, "add", room, fmt.Sprintf("+%d capped at %d", inc.amount, inc.cap))
			default:
				st.add(inc.source, "add", inc.amount, "")
			}
		}
		c.applyModifiers(&st, "ability:"+a)
		if st.Value > 30 || st.Value < 1 {
			limit := 30
			if st.Value < 1 {
				limit = 1
			}
			st.add("Hard limit", "set", limit, "scores stay between 1 and 30")
		}
		st.Roll, st.Advantage, st.Disadvantage = "", nil, nil
		check := Stat{}
		check.add(AbilityName(a)+" modifier", "base", mod(st.Value), "")
		c.rollModifiers(&check, RollTargets("check", a)...)
		sh.Abilities[a] = Ability{Score: st, Modifier: mod(st.Value), Check: check}
	}
}

func (c *computer) abilityMod(a string) int { return c.sheet.Abilities[a].Modifier }

// AbilityName is an ability's code as its name: wis → Wisdom.
func AbilityName(code string) string {
	for name, c := range abilityNames {
		if c == code {
			return strings.ToUpper(name[:1]) + name[1:]
		}
	}
	return code
}

func abilityLabel(a string) string {
	if a == "" {
		return "Ability modifier"
	}
	return strings.ToUpper(a[:1]) + a[1:] + " modifier"
}

func (c *computer) saves() {
	proficient := map[string]string{}
	if cls := c.s.Class; cls != nil {
		for _, a := range cls.SavingThrows {
			proficient[a] = cls.Name
		}
	}
	for _, e := range c.effects(false, "saving_throw_proficiency") {
		if _, ok := proficient[e.Ability]; !ok && e.Ability != "" {
			proficient[e.Ability] = e.src.label
		}
	}
	for _, ch := range c.choices {
		if a := pickValue(ch); ch.Kind == "saving_throw" && a != "" {
			if _, ok := proficient[a]; !ok {
				proficient[a] = c.choiceSource(ch)
			}
		}
	}
	c.sheet.SavingThrows = map[string]Save{}
	for _, a := range Abilities {
		sv := Save{}
		sv.add(abilityLabel(a), "base", c.abilityMod(a), "")
		if from, ok := proficient[a]; ok {
			sv.Proficient = true
			sv.add("Proficiency ("+from+")", "add", c.pb, "")
		}
		c.rollBonuses(&sv.Stat, "saving_throw", "saving_throw:"+a)
		c.rollModifiers(&sv.Stat, "saving_throw", "saving_throw:"+a)
		c.applyModifiers(&sv.Stat, "saving_throw")
		c.applyModifiers(&sv.Stat, "saving_throw:"+a)
		c.sheet.SavingThrows[a] = sv
	}
	c.sheet.DeathSave = Stat{}
	c.rollBonuses(&c.sheet.DeathSave, "saving_throw")
	c.rollModifiers(&c.sheet.DeathSave, "saving_throw")
	c.applyModifiers(&c.sheet.DeathSave, "saving_throw")
	for _, e := range c.effects(false, "roll_modifier") {
		if len(e.Vs) > 0 {
			c.sheet.Conditional = append(c.sheet.Conditional, RollNote{Mod: e.Mod, On: e.On,
				Condition: strings.Join(e.Vs, " or "), Source: e.src.label, Text: e.Text})
		}
	}
}

func (c *computer) skills() {
	pb := c.pb
	proficient := map[string]string{} // skill -> where the proficiency comes from
	sources := map[string][]string{}  // skill -> every source of it, to warn about duplicates
	if b := c.s.Background; b != nil {
		for _, sk := range b.Skills {
			if code := SkillCode(sk); code != "" {
				proficient[code] = "Background: " + b.Name
				sources[code] = append(sources[code], proficient[code])
			}
		}
	}
	expertise := map[string]string{}
	for _, e := range c.effects(false, "skill_proficiency", "expertise") {
		code := SkillCode(e.Skill)
		switch {
		case code == "":
		case e.Type == "skill_proficiency":
			if _, ok := proficient[code]; !ok {
				proficient[code] = e.src.label
			}
			sources[code] = append(sources[code], e.src.label)
		default:
			expertise[code] = e.src.label
		}
	}
	for _, ch := range c.choices {
		if ch.Kind != "skill" && ch.Kind != "expertise" {
			continue
		}
		code := SkillCode(pickValue(ch))
		if code == "" {
			continue
		}
		from := c.choiceSource(ch)
		if ch.Kind == "skill" {
			proficient[code] = from
			sources[code] = append(sources[code], from)
		} else {
			expertise[code] = from
		}
	}
	for _, code := range slices.Sorted(maps.Keys(sources)) {
		c.warnDuplicate(skillName(code), sources[code])
	}
	c.sheet.Skills = map[string]Skill{}
	for code, a := range SkillAbility {
		sk := Skill{Ability: a, Proficiency: "none"}
		sk.add(abilityLabel(a), "base", c.abilityMod(a), "")
		if from, ok := proficient[code]; ok {
			sk.Proficient, sk.Proficiency = true, "proficient"
			sk.add("Proficiency ("+from+")", "add", pb, "")
		} else if c.halfProficiency(&sk.Stat) {
			sk.Proficiency = "half"
		}
		if from, ok := expertise[code]; ok {
			sk.Expertise = true
			if sk.Proficient {
				sk.Proficiency = "expertise"
				sk.add("Expertise ("+from+")", "add", pb, "")
			} else {
				sk.Inactive = append(sk.Inactive, Contribution{Source: "Expertise (" + from + ")", Op: "add", Value: pb, Note: "needs proficiency"})
			}
		}
		c.rollBonuses(&sk.Stat, "ability_check", "ability_check:"+a, "ability_check:"+code)
		c.rollModifiers(&sk.Stat, "ability_check", "ability_check:"+a, "ability_check:"+code)
		c.applyModifiers(&sk.Stat, "ability_check:"+code)
		c.sheet.Skills[code] = sk
	}
	c.sheet.Passive = map[string]Stat{}
	for _, code := range []string{"perception", "investigation", "insight"} {
		st := Stat{}
		st.add("Base", "base", 10, "")
		st.add(strings.ToUpper(code[:1])+code[1:], "add", c.sheet.Skills[code].Value, "")
		c.applyModifiers(&st, "passive:"+code)
		st.Roll, st.Advantage, st.Disadvantage = "", nil, nil
		c.sheet.Passive[code] = st
	}
}

// choiceSource names where a choice came from: the choice that granted it, or its slot.
func (c *computer) choiceSource(ch Choice) string {
	if g, ok := c.byID[ch.GrantedBy]; ok && g.RefName != "" {
		return g.RefName
	}
	if strings.HasPrefix(ch.Slot, "class:") && c.s.Class != nil {
		return c.s.Class.Name
	}
	return ch.Slot
}

// skillName is a skill code in words: sleight_of_hand -> Sleight of Hand.
func skillName(code string) string {
	words := strings.Split(code, "_")
	for i, w := range words {
		if w != "of" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}
