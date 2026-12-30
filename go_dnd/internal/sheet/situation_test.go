package sheet

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// conditionAtoms are the conditions as the tests need them: 2024 unless the test swaps exhaustion's.
var conditionAtoms = map[string][]Effect{
	"poisoned": {{Type: "roll_modifier", Mod: "disadvantage", On: []string{"attack", "ability_check"}}},
	"paralyzed": {{Type: "implies", Conditions: []string{"incapacitated"}},
		{Type: "auto_fail_save", On: []string{"saving_throw:str", "saving_throw:dex"}}},
	"incapacitated": {{Type: "roll_modifier", Mod: "disadvantage", On: []string{"initiative"}}},
	"grappled":      {{Type: "speed_set", Value: intp(0)}},
	"exhaustion": {{Type: "roll_bonus", Amount: intp(-2), Scale: "exhaustion",
		On: []string{"ability_check", "attack", "saving_throw"}}, {Type: "speed", Amount: intp(-5), Scale: "exhaustion"}},
}

var exhaustion2014 = []Effect{
	{Type: "roll_modifier", Mod: "disadvantage", On: []string{"ability_check"}, Level: intp(1)},
	{Type: "roll_modifier", Mod: "disadvantage", On: []string{"attack", "saving_throw"}, Level: intp(3)},
	{Type: "speed_set", Value: intp(0), Level: intp(5)},
}

func playing(play Play) Sheet {
	if play.Conditions == nil {
		play.Conditions = conditionAtoms
	}
	scores := map[string]int{"str": 10, "dex": 10, "con": 10, "int": 10, "wis": 10, "cha": 10}
	return Compute(Snapshot{Level: 3, AbilityMethod: "manual", BaseScores: scores, Play: &play})
}

func condition(code string) PlayEffect {
	return PlayEffect{ID: uuid.New(), Name: conditionName(code), Condition: code}
}

func labels(rows []Bonus) []string {
	var out []string
	for _, b := range rows {
		out = append(out, b.Label+" "+b.Die+" "+b.Apply)
	}
	return out
}

// One Bless from two casters, a Bardic Inspiration die from its bard (offered, spent with its own effect), and
// Poisoned's disadvantage, each on the stats it applies to.
func TestSituationRows(t *testing.T) {
	bless := uuid.New()
	blessAtoms := []Effect{{Type: "roll_bonus", Die: "1d4", On: []string{"attack", "saving_throw"}}}
	bardic := PlayEffect{ID: uuid.New(), Name: "Bardic Inspiration",
		Given: []GivenBonus{{Feature: "Bardic Inspiration", Die: "1d6", On: []string{"ability_check"}, Limit: "once"}}}
	sh := playing(Play{Effects: []PlayEffect{
		{ID: uuid.New(), Name: "Bless", SpellID: &bless, Atoms: blessAtoms},
		{ID: uuid.New(), Name: "Bless", SpellID: &bless, Atoms: blessAtoms},
		condition("poisoned"), bardic,
	}})
	if got := labels(sh.SavingThrows["wis"].Bonuses); !slices.Equal(got, []string{"Bless 1d4 always"}) {
		t.Errorf("save rows %v, want Bless once", got)
	}
	if sh.SavingThrows["wis"].Value != 0 {
		t.Errorf("the save's number %d: a die isn't in it", sh.SavingThrows["wis"].Value)
	}
	skill := sh.Skills["stealth"]
	if got := labels(skill.Bonuses); !slices.Equal(got, []string{"Bardic Inspiration 1d6 offered"}) {
		t.Errorf("skill rows %v", got)
	}
	if b := skill.Bonuses[0]; !b.Once || b.EffectID == nil || *b.EffectID != bardic.ID {
		t.Errorf("the bard's die is spent with its own effect: %+v", b)
	}
	if len(skill.Modes) != 1 || skill.Modes[0].Key != "condition:poisoned" || !skill.Modes[0].Harmful || skill.Modes[0].Skippable {
		t.Errorf("skill modes %+v, want Poisoned's, harmful, not the player's to skip", skill.Modes)
	}
	if len(sh.SavingThrows["wis"].Modes) != 0 {
		t.Errorf("Poisoned isn't on saves: %+v", sh.SavingThrows["wis"].Modes)
	}
	if len(sh.Situation.Bonuses) != 2 || len(sh.Situation.Modes) != 1 {
		t.Errorf("the strip's rows %+v", sh.Situation)
	}
}

// Guidance 2024: a skill picked applies to that skill's checks; none picked, it's offered on any check. Always on, it
// adds to every check and is never spent.
func TestGuidance(t *testing.T) {
	spellID := uuid.New()
	atom := Effect{Type: "roll_bonus", Die: "1d4", On: []string{"ability_check"}, Kind: "skill",
		Choice: &EffectChoice{Any: true, Count: 1}, Limit: "once"}
	picked, ok := effectBonus(PlayEffect{ID: uuid.New(), Name: "Guidance", SpellID: &spellID, Choice: "stealth"}, atom)
	if !ok || picked.Apply != ApplyAlways || !slices.Equal(picked.On, []string{"ability_check:stealth"}) || !picked.Once {
		t.Errorf("picked: %+v", picked)
	}
	open, _ := effectBonus(PlayEffect{ID: uuid.New(), Name: "Guidance", SpellID: &spellID}, atom)
	if open.Apply != ApplyOffered || !slices.Equal(open.On, []string{"ability_check"}) {
		t.Errorf("none picked: %+v", open)
	}
	scores := map[string]int{"str": 10, "dex": 10, "con": 10, "int": 10, "wis": 10, "cha": 10}
	sh := Compute(Snapshot{Level: 1, BaseScores: scores, AlwaysOn: []AlwaysOnSpell{{SpellID: spellID, Name: "Guidance",
		Effects: []Effect{atom}}}})
	b := sh.Abilities["wis"].Check.Bonuses
	if len(b) != 1 || b[0].Key != "always:"+spellID.String() || !b[0].AlwaysOn || b[0].Once || b[0].EffectID != nil {
		t.Errorf("always on: %+v", b)
	}
	cast := PlayEffect{ID: uuid.New(), Name: "Guidance", SpellID: &spellID, Atoms: []Effect{atom}}
	both := Compute(Snapshot{Level: 1, BaseScores: scores, Play: &Play{Effects: []PlayEffect{cast}},
		AlwaysOn: []AlwaysOnSpell{{SpellID: spellID, Name: "Guidance", Effects: []Effect{atom}}}})
	if b := both.Abilities["wis"].Check.Bonuses; len(b) != 1 || !b[0].AlwaysOn {
		t.Errorf("always on and cast: %+v, want the switch's d4 only", b)
	}
}

// 2024 exhaustion: -2 a level on every d20 test, -5 feet a level; only a DM may skip it.
func TestExhaustion2024(t *testing.T) {
	sh := playing(Play{Exhaustion: 2})
	rows := sh.SavingThrows["wis"].Bonuses
	if len(rows) != 1 || rows[0].Key != "exhaustion" || rows[0].Amount != -4 || rows[0].Skippable {
		t.Errorf("save rows %+v, want -4 from exhaustion, not a player's to skip", rows)
	}
	if len(sh.Attacks[0].DamageRoll.Bonuses) != 0 {
		t.Errorf("damage isn't a d20 test: %+v", sh.Attacks[0].DamageRoll.Bonuses)
	}
	if got := sh.Speed["walk"].Value; got != 20 {
		t.Errorf("speed %d, want 30 - 10", got)
	}
	if dm := playing(Play{Exhaustion: 2, DM: true}); !dm.SavingThrows["wis"].Bonuses[0].Skippable {
		t.Error("a DM may skip it")
	}
}

// 2014 exhaustion: disadvantage on checks from level 1, on attacks and saves from 3, Speed 0 from 5; one row.
func TestExhaustion2014(t *testing.T) {
	conditions := map[string][]Effect{"exhaustion": exhaustion2014}
	one := playing(Play{Exhaustion: 1, Conditions: conditions})
	if len(one.Skills["stealth"].Modes) != 1 || len(one.SavingThrows["wis"].Modes) != 0 || len(one.Attacks[0].Bonus.Modes) != 0 {
		t.Errorf("level 1: checks only")
	}
	three := playing(Play{Exhaustion: 3, Conditions: conditions})
	if len(three.SavingThrows["wis"].Modes) != 1 || len(three.Situation.Modes) != 1 {
		t.Errorf("level 3: saves too, in one row: %+v", three.Situation.Modes)
	}
	if five := playing(Play{Exhaustion: 5, Conditions: conditions}); five.Speed["walk"].Value != 0 {
		t.Errorf("level 5: speed %d, want 0", five.Speed["walk"].Value)
	}
}

// Paralyzed fails Strength and Dexterity saves and counts as Incapacitated (its initiative disadvantage here).
func TestParalyzed(t *testing.T) {
	sh := playing(Play{Effects: []PlayEffect{condition("paralyzed")}})
	modes := sh.SavingThrows["dex"].Modes
	if len(modes) != 1 || modes[0].Mode != ModeFail || modes[0].Label != "Paralyzed" {
		t.Errorf("dex save modes %+v, want it to fail", modes)
	}
	if len(sh.SavingThrows["wis"].Modes) != 0 {
		t.Errorf("wis save modes %+v", sh.SavingThrows["wis"].Modes)
	}
	if m := sh.Initiative.Modes; len(m) != 1 || m[0].Label != "Incapacitated (from Paralyzed)" {
		t.Errorf("initiative modes %+v, want the implied Incapacitated", m)
	}
	both := playing(Play{Effects: []PlayEffect{condition("paralyzed"), condition("incapacitated")}})
	if m := both.Initiative.Modes; len(m) != 1 || m[0].Label != "Incapacitated" {
		t.Errorf("with Incapacitated too: %+v, want it once, its own", m)
	}
}

// Grappled: Speed 0 after every add, and it can't increase.
func TestGrappled(t *testing.T) {
	sh := playing(Play{Exhaustion: 1, Effects: []PlayEffect{condition("grappled")}})
	walk := sh.Speed["walk"]
	if walk.Value != 0 || walk.Contributions[len(walk.Contributions)-1].Source != "Grappled" {
		t.Errorf("walk %+v, want 0 set by Grappled last", walk)
	}
}

// Uses atoms: Rage's from the class table, 2014's by level, Bardic Inspiration's Charisma modifier (at least 1) and a
// short rest's from level 5.
func TestResources(t *testing.T) {
	scores := map[string]int{"str": 10, "dex": 10, "con": 10, "int": 10, "wis": 10, "cha": 14}
	compute := func(level int, features ...Feature) []Resource {
		cls := &Class{Name: "Test", Slug: "test", Features: features,
			Table: []LevelRow{{Level: level, Columns: map[string]any{"Rages": float64(3)}}}}
		return Compute(Snapshot{Level: level, BaseScores: scores, Class: cls}).Resources
	}
	rage := Feature{Name: "Rage", Level: 1, Effects: []Effect{{Type: "uses", Resource: "rages", Table: "Rages", ShortRest: "one"}}}
	if got := compute(3, rage); len(got) != 1 || got[0].Max != 3 || got[0].Name != "Rage" || got[0].ShortRest != ShortRestOne {
		t.Errorf("rage: %+v", got)
	}
	rage2014 := Feature{Name: "Rage", Level: 1, Effects: []Effect{{Type: "uses", Resource: "rages",
		ByLevel: map[string]int{"1": 2, "3": 3, "6": 4, "20": 0}}}}
	if got := compute(4, rage2014); len(got) != 1 || got[0].Max != 3 || got[0].ShortRest != ShortRestNone {
		t.Errorf("2014 rage at 4: %+v", got)
	}
	if got := compute(20, rage2014); len(got) != 0 {
		t.Errorf("2014 rage at 20 is unlimited: %+v", got)
	}
	bardic := Feature{Name: "Bardic Inspiration", Level: 1, Effects: []Effect{{Type: "uses", Resource: "bardic_inspiration",
		Ability: "cha", Min: intp(1), ShortRestFrom: intp(5)}}}
	if got := compute(4, bardic); len(got) != 1 || got[0].Max != 2 || got[0].ShortRest != ShortRestNone {
		t.Errorf("bardic at 4: %+v", got)
	}
	if got := compute(5, bardic); got[0].ShortRest != ShortRestAll {
		t.Errorf("bardic at 5: %+v", got)
	}
}
