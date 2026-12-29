package sheet

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Contribution is one thing that adds up to a number.
type Contribution struct {
	Source string `json:"source"`
	Op     string `json:"op"` // base, add, set, min
	Value  int    `json:"value"`
	Note   string `json:"note,omitempty"`
}

// Stat is a computed number and what made it.
type Stat struct {
	Value         int            `json:"value"`
	Contributions []Contribution `json:"contributions"`
	Inactive      []Contribution `json:"inactive,omitempty"`
	// Roll is advantage, disadvantage or normal; Advantage / Disadvantage list the sources.
	Roll         string   `json:"roll,omitempty"`
	Advantage    []string `json:"advantage,omitempty"`
	Disadvantage []string `json:"disadvantage,omitempty"`
	// the situation's rows on this roll (Bless's 1d4, Poisoned's disadvantage): not in Value, added when rolled
	Bonuses []Bonus      `json:"bonuses,omitempty"`
	Modes   []ModeSource `json:"modes,omitempty"`
}

func (s *Stat) add(source, op string, value int, note string) {
	s.Contributions = append(s.Contributions, Contribution{Source: source, Op: op, Value: value, Note: note})
	switch op {
	case "set":
		s.Value = value
	default:
		s.Value += value
	}
}

// Ability is a score and its modifier.
type Ability struct {
	Score    Stat `json:"score"`
	Modifier int  `json:"modifier"`
	// a check with it: the modifier, and what the situation and feats add
	Check Stat `json:"check"`
}

// Skill is a skill bonus.
type Skill struct {
	Stat
	Ability    string `json:"ability"`
	Proficient bool   `json:"proficient"`
	Expertise  bool   `json:"expertise"` // picked; it only counts with proficiency
	// what the bonus adds: none, half (Jack of All Trades), proficient, expertise (counted)
	Proficiency string `json:"proficiency"`
}

// Save is a saving throw bonus.
type Save struct {
	Stat
	Proficient bool `json:"proficient"`
}

// Issue is something the player should look at. Errors break a hard rule; warnings don't block; info
// is an approved exception.
type Issue struct {
	Severity string `json:"severity"` // error | warning | info
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// FeatureRef is a feature the character has at this level.
type FeatureRef struct {
	Name   string `json:"name"`
	Level  int    `json:"level"`
	Source string `json:"source"`
}

// Defense is a resistance, immunity or vulnerability.
type Defense struct {
	Type    string `json:"type"`    // resistance, immunity, vulnerability
	Against string `json:"against"` // a damage type (fire) or a condition (charmed)
	Source  string `json:"source"`
}

// RollNote is an advantage or disadvantage that only applies sometimes ("to end the Poisoned
// condition"), so it can't be folded into a number.
type RollNote struct {
	Mod       string   `json:"mod"` // advantage | disadvantage
	On        []string `json:"on"`  // saving_throw, ability_check
	Condition string   `json:"condition,omitempty"`
	Source    string   `json:"source"`
	Text      string   `json:"text,omitempty"`
}

// Sheet is the computed sheet.
type Sheet struct {
	Level            int                `json:"level"`
	ProficiencyBonus Stat               `json:"proficiency_bonus"`
	Abilities        map[string]Ability `json:"abilities"`
	SavingThrows     map[string]Save    `json:"saving_throws"`
	// a death save: a save with no ability, so only what adds to every save (Bless, a Ring of Protection)
	DeathSave  Stat             `json:"death_save"`
	Skills     map[string]Skill `json:"skills"`
	Passive    map[string]Stat  `json:"passive"`
	Initiative Stat             `json:"initiative"`
	ArmorClass Stat             `json:"armor_class"`
	HitPoints  struct {
		Max     Stat   `json:"max"`
		HitDice string `json:"hit_dice"`
	} `json:"hit_points"`
	Speed         map[string]Stat     `json:"speed"`
	Senses        map[string]Stat     `json:"senses"` // darkvision, blindsight, ...: the range in feet
	Size          string              `json:"size"`
	Features      []FeatureRef        `json:"features"`
	Proficiencies map[string][]string `json:"proficiencies"`
	Resistances   []Defense           `json:"resistances"`
	Conditional   []RollNote          `json:"conditional"`
	Attacks       []Attack            `json:"attacks"`
	// what this character gives others to roll (Bardic Inspiration's die)
	Gives        []GivenBonus       `json:"gives,omitempty"`
	Spellcasting *SpellcastingSheet `json:"spellcasting"` // null when the character doesn't cast
	Spells       []GrantedSpell     `json:"spells"`       // from feats and species traits
	ClassTable   map[string]any     `json:"class_table,omitempty"`
	ChoicePoints []ChoicePoint      `json:"choice_points"`
	Issues       []Issue            `json:"issues"`
	// NotComputed lists what the sheet can't work out yet (until the catalog has the data)
	NotComputed []string `json:"not_computed"`
	// its class resources (uses atoms: Rage, Bardic Inspiration) and the actions its features give (Cunning Action),
	// for the table
	Resources      []Resource      `json:"resources,omitempty"`
	GrantedActions []GrantedAction `json:"granted_actions,omitempty"`
	// every situation row, for the roll strip (the stats list the ones that apply to them)
	Situation Situation `json:"-"`
}

// GivenBonus is a bonus this character gives another creature (Bardic Inspiration), at this character's level. An
// effect with this Feature and this character as its source carries it.
type GivenBonus struct {
	// its source's slot: class:bard:bardic-inspiration
	Feature string   `json:"feature"`
	Name    string   `json:"name"`
	Die     string   `json:"die"`
	On      []string `json:"on"`
	Apply   string   `json:"apply,omitempty"`
	Limit   string   `json:"limit,omitempty"`
	Text    string   `json:"text,omitempty"`
}

// Abilities in sheet order.
var Abilities = []string{"str", "dex", "con", "int", "wis", "cha"}

var abilityNames = map[string]string{"strength": "str", "dexterity": "dex", "constitution": "con",
	"intelligence": "int", "wisdom": "wis", "charisma": "cha"}

// AbilityCode reads "Intelligence" (or "int") as int; "" when it isn't an ability.
func AbilityCode(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if code, ok := abilityNames[n]; ok {
		return code
	}
	if slices.Contains(Abilities, n) {
		return n
	}
	return ""
}

// SkillAbility is each skill's ability.
var SkillAbility = map[string]string{
	"acrobatics": "dex", "animal_handling": "wis", "arcana": "int", "athletics": "str", "deception": "cha",
	"history": "int", "insight": "wis", "intimidation": "cha", "investigation": "int", "medicine": "wis",
	"nature": "int", "perception": "wis", "performance": "cha", "persuasion": "cha", "religion": "int",
	"sleight_of_hand": "dex", "stealth": "dex", "survival": "wis",
}

// SkillCode reads "Sleight of Hand" as sleight_of_hand; "" when it isn't a skill.
func SkillCode(name string) string {
	code := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "_")
	if _, ok := SkillAbility[code]; ok {
		return code
	}
	return ""
}

var methodLabel = map[string]string{"point_buy": "Point buy", "standard_array": "Standard array", "rolled": "Rolled", "manual": "Manual"}

func mod(score int) int {
	if score >= 10 {
		return (score - 10) / 2
	}
	return -((11 - score) / 2)
}

func signed(n int) string { return fmt.Sprintf("%+d", n) }

// computer holds the snapshot filtered to the level being computed.
type computer struct {
	s           Snapshot
	level       int
	pb          int
	choices     []Choice
	byID        map[string]Choice // every choice
	active      map[string]Choice // the choices made by this level
	items       []Item
	modifiers   []Modifier
	off         []offModifier       // modifiers that don't apply at this level, for the hover
	sources     []effectSource      // feats and species traits with effects
	options     map[string][]string // grant's choice id -> the named options picked for it
	preset      map[string]bool     // feat choices whose option the background fixed
	asiCap      map[string]int      // grant's choice id -> its ability increases' cap (20, or 30 for boons)
	points      []ChoicePoint
	notComputed []string
	armored     bool // wearing armor (a shield isn't armor)
	heavy       bool // wearing Heavy armor
	shield      bool // using a shield
	sheet       *Sheet
}

type offModifier struct {
	Modifier
	reason string
}

// Compute is the sheet for s at s.Level.
func Compute(s Snapshot) Sheet {
	level := min(max(s.Level, 1), 20)
	c := &computer{s: s, level: level, pb: 2 + (level-1)/4, byID: map[string]Choice{}, active: map[string]Choice{},
		preset: map[string]bool{}, asiCap: map[string]int{}, sheet: &Sheet{Level: level}}
	for _, ch := range s.Choices {
		c.byID[ch.ID] = ch
		if ch.Level <= level {
			c.choices = append(c.choices, ch)
			c.active[ch.ID] = ch
		}
	}
	for _, it := range s.Items {
		if it.LevelReceived == nil || *it.LevelReceived <= level {
			c.items = append(c.items, it)
		}
	}
	for _, m := range s.Modifiers {
		switch {
		case !m.Active:
			c.off = append(c.off, offModifier{m, "switched off"})
		case m.FromLevel != nil && *m.FromLevel > level:
			c.off = append(c.off, offModifier{m, fmt.Sprintf("from level %d", *m.FromLevel)})
		default:
			c.modifiers = append(c.modifiers, m)
		}
	}
	sh := c.sheet
	sh.Resistances, sh.Conditional, sh.Issues = []Defense{}, []RollNote{}, []Issue{}
	c.notComputed = []string{
		"active features (Weapon Mastery picks)",
		"magic weapon and armor bonuses (+1 Longsword)",
		"carrying capacity",
	}
	sh.ProficiencyBonus = Stat{}
	sh.ProficiencyBonus.add(fmt.Sprintf("Level %d", level), "base", c.pb, "")
	c.gear()
	c.classTable()
	c.collectSources()
	c.abilities()
	c.saves()
	c.skills()
	c.initiative()
	c.armorClass()
	c.hitPoints()
	c.speed()
	c.playSpeeds()
	c.senses()
	c.features()
	c.resources()
	c.grantedActions()
	c.proficiencies()
	c.spellcasting()
	// before the attacks: an Always on cantrip a feat grants (True Strike) attacks with the feat's ability
	c.grantedSpells()
	c.attacks()
	c.givenBonuses()
	c.situation()
	c.attachSituation()
	c.choicePoints()
	c.unappliedModifiers()
	c.issues()
	sh.Issues = append(sh.Issues, s.RuleIssues...)
	sh.NotComputed = c.notComputed
	return *sh
}

// modifiersFor are the active modifiers on a target, in order.
func (c *computer) modifiersFor(target string) []Modifier {
	var out []Modifier
	for _, m := range c.modifiers {
		if m.Target == target {
			out = append(out, m)
		}
	}
	return out
}

func modifierSource(m Modifier) string {
	if m.AddedAs == "dm" {
		return "DM: " + m.Label
	}
	return m.Label
}

// number reads a modifier's value as an integer (2, -1); ok is false for dice or formulas.
func number(raw json.RawMessage) (int, bool) {
	var n float64
	if err := json.Unmarshal(raw, &n); err != nil || n != float64(int(n)) {
		return 0, false
	}
	return int(n), true
}

// applyModifiers applies the target's modifiers in one order, whatever the rows' order: the highest set
// replaces the value so far, then every add, then min. It records adv/disadv, and lists the target's
// modifiers that don't apply at this level as inactive.
func (c *computer) applyModifiers(st *Stat, target string) {
	c.listOff(st, target)
	modifiers := c.modifiersFor(target)
	byOp := func(op string) []Modifier {
		return slices.DeleteFunc(slices.Clone(modifiers), func(m Modifier) bool { return m.Op != op })
	}
	sets := slices.DeleteFunc(byOp("set"), func(m Modifier) bool { _, ok := number(m.Value); return !ok })
	if len(sets) > 0 {
		valueOf := func(m Modifier) int { n, _ := number(m.Value); return n }
		highest := 0
		for i, m := range sets {
			if valueOf(m) > valueOf(sets[highest]) {
				highest = i
			}
		}
		for i, m := range sets {
			if i != highest {
				st.Inactive = append(st.Inactive, Contribution{Source: modifierSource(m), Op: "set", Value: valueOf(m),
					Note: "lower than " + modifierSource(sets[highest])})
			}
		}
		st.add(modifierSource(sets[highest]), "set", valueOf(sets[highest]), "")
	}
	for _, m := range byOp("add") {
		if n, ok := number(m.Value); ok {
			st.add(modifierSource(m), "add", n, "")
		}
	}
	for _, m := range byOp("min") { // "becomes at least" (Gauntlets of Ogre Power)
		if n, ok := number(m.Value); ok {
			if n > st.Value {
				st.add(modifierSource(m), "set", n, fmt.Sprintf("at least %d", n))
			} else {
				st.Inactive = append(st.Inactive, Contribution{Source: modifierSource(m), Op: "min", Value: n, Note: "already higher"})
			}
		}
	}
	for _, m := range byOp("adv") {
		st.Advantage = append(st.Advantage, modifierSource(m))
	}
	for _, m := range byOp("disadv") {
		st.Disadvantage = append(st.Disadvantage, modifierSource(m))
	}
	setRoll(st)
}

func (c *computer) listOff(st *Stat, target string) {
	for _, m := range c.off {
		if m.Target == target {
			n, _ := number(m.Value)
			st.Inactive = append(st.Inactive, Contribution{Source: modifierSource(m.Modifier), Op: m.Op, Value: n, Note: m.reason})
		}
	}
}

func setRoll(st *Stat) {
	switch {
	case len(st.Advantage) > 0 && len(st.Disadvantage) == 0:
		st.Roll = "advantage"
	case len(st.Disadvantage) > 0 && len(st.Advantage) == 0:
		st.Roll = "disadvantage"
	case len(st.Advantage) > 0:
		st.Roll = "normal" // both cancel
	default:
		st.Roll = ""
	}
}

// rollModifiers adds the advantage / disadvantage that feats, traits and equipped items give on a
// roll ("saving_throw:int", "ability_check:stealth"); ones tied to a condition go to the sheet's
// conditional notes instead (once, from the caller that owns them).
func (c *computer) rollModifiers(st *Stat, on ...string) {
	matches := func(list []string) bool {
		return slices.ContainsFunc(list, func(o string) bool { return slices.Contains(on, o) })
	}
	for _, e := range c.effects(false, "roll_modifier") {
		if len(e.Vs) == 0 && matches(e.On) {
			c.addRoll(st, e.Mod, e.src.label)
		}
	}
	for _, it := range c.items {
		if !it.Equipped {
			continue
		}
		for _, e := range it.Effects {
			if e.Type == "roll_modifier" && len(e.Vs) == 0 && matches(e.On) {
				c.addRoll(st, e.Mod, it.Name)
			}
		}
	}
}

// rollBonuses adds the bonuses feats and features give to a roll (Aura of Protection on saving
// throws: the Charisma modifier, minimum +1).
func (c *computer) rollBonuses(st *Stat, on ...string) {
	for _, e := range c.effects(false, "roll_bonus") {
		// a die is rolled with the roll (sheetroll), and another creature's bonus isn't this one's
		if e.Die != "" || e.Holder == "others" {
			continue
		}
		if slices.ContainsFunc(e.On, func(o string) bool { return slices.Contains(on, o) }) {
			n, note := c.amount(e.Effect, c.level)
			st.add(e.src.label, "add", n, note)
		}
	}
}

// halfProficiency is Jack of All Trades: half the proficiency bonus (rounded down) on ability checks
// that don't already add it. Reports whether it applied.
func (c *computer) halfProficiency(st *Stat) bool {
	for _, e := range c.effects(false, "half_proficiency") {
		if slices.Contains(e.On, "ability_check") {
			st.add(e.src.label, "add", c.pb/2, "half proficiency bonus")
			return true
		}
	}
	return false
}

// classTable is the class table's other columns at this level (Rages, Martial Arts).
func (c *computer) classTable() {
	if cls := c.s.Class; cls != nil {
		if r := c.row(cls.Table); r != nil && len(r.Columns) > 0 {
			c.sheet.ClassTable = r.Columns
		}
	}
}

func (c *computer) addRoll(st *Stat, mod, source string) {
	switch mod {
	case "advantage":
		st.Advantage = append(st.Advantage, source)
	case "disadvantage":
		st.Disadvantage = append(st.Disadvantage, source)
	}
}

// givenBonuses: roll_bonus atoms for others (holder others), their die from the atom or the class table.
func (c *computer) givenBonuses() {
	for _, e := range c.effects(false, "roll_bonus") {
		if e.Holder != "others" {
			continue
		}
		die := e.Die
		if die == "" && e.Table != "" {
			die = c.tableText(e.Table)
		}
		if die == "" || e.src.slot == "" {
			continue
		}
		_, name, found := strings.Cut(e.src.label, ": ")
		if !found {
			name = e.src.label
		}
		c.sheet.Gives = append(c.sheet.Gives, GivenBonus{Feature: e.src.slot, Name: name, Die: die, On: e.On,
			Apply: e.Apply, Limit: e.Limit, Text: e.Text})
	}
}
