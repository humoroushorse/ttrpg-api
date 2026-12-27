package sheetroll

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheet"
)

var (
	bless = Bonus{Key: "effect:bless", Label: "Bless", Die: "1d4", On: []string{"attack", "saving_throw"}, Apply: ApplyAlways}
	bane  = Bonus{Key: "effect:bane", Label: "Bane", Die: "-1d4", On: []string{"attack", "saving_throw"}, Apply: ApplyAlways,
		Harmful: true}
	dieID = uuid.New()
	bard  = Bonus{Key: "effect:bardic", Label: "Bardic Inspiration", Die: "1d8", On: []string{"attack", "ability_check", "saving_throw"},
		Apply: ApplyOffered, Once: true, EffectID: &dieID}
	poisoned   = ModeSource{Key: "condition:poisoned", Label: "Poisoned", Mode: dice.Disadvantage, On: []string{"attack", "ability_check"}, Harmful: true}
	frightened = ModeSource{Key: "condition:frightened", Label: "Frightened", Mode: dice.Disadvantage, On: []string{"attack", "ability_check"},
		Situational: true, Harmful: true}
	paralyzed = ModeSource{Key: "condition:paralyzed:fail", Label: "Paralyzed", Mode: sheet.ModeFail, On: []string{"saving_throw:str",
		"saving_throw:dex", "saving_throw:wis"}, Harmful: true}
)

var attack = Request{Kind: KindAttack, Attack: "Longsword"}

// Situation is the rows a test puts on the character; build lists them on the test sheet's stats as the sheet does.
type Situation struct {
	Bonuses []Bonus
	Modes   []ModeSource
}

func build(t *testing.T, r Request, sit Situation) Built {
	t.Helper()
	s := testSheet()
	attach := func(st *sheet.Stat, to []string) {
		on := func(list []string) bool {
			return slices.ContainsFunc(list, func(o string) bool { return slices.Contains(to, o) })
		}
		for _, b := range sit.Bonuses {
			if on(b.On) {
				st.Bonuses = append(st.Bonuses, b)
			}
		}
		for _, m := range sit.Modes {
			if on(m.On) {
				st.Modes = append(st.Modes, m)
			}
		}
	}
	for code, save := range s.SavingThrows {
		attach(&save.Stat, sheet.RollTargets("save", code))
		s.SavingThrows[code] = save
	}
	for code, ability := range s.Abilities {
		attach(&ability.Check, sheet.RollTargets("check", code))
		s.Abilities[code] = ability
	}
	for code, skill := range s.Skills {
		attach(&skill.Stat, sheet.RollTargets("skill", code))
		s.Skills[code] = skill
	}
	attach(&s.Initiative, sheet.RollTargets("initiative", ""))
	for i := range s.Attacks {
		attach(&s.Attacks[i].Bonus, sheet.RollTargets("attack", s.Attacks[i].Kind))
		damage := sheet.Stat{}
		attach(&damage, sheet.RollTargets("damage", ""))
		s.Attacks[i].DamageRoll.Bonuses = damage.Bonuses
	}
	b, err := Build(s, r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAlwaysBonusesAreAddedAndLabelled(t *testing.T) {
	b := build(t, attack, Situation{Bonuses: []Bonus{bless, bane}})
	want := "1d20 + 3[Str modifier] + 2[Proficiency bonus] + 1d4[Bless] - 1d4[Bane]"
	if got := b.Expression.String(); got != want {
		t.Errorf("%q, want %q", got, want)
	}
	// Bless isn't on skill checks
	if got := build(t, Request{Kind: KindSkill, Skill: "sleight_of_hand"}, Situation{Bonuses: []Bonus{bless}}).Expression.String(); got != "1d20 + 7[Bonus]" {
		t.Errorf("skill: %q", got)
	}
}

func TestOfferedBonusesOnlyWhenUsedAndSpentOnce(t *testing.T) {
	sit := Situation{Bonuses: []Bonus{bard}}
	if b := build(t, attack, sit); len(b.Spent) != 0 || slices.ContainsFunc(b.Expression, func(term dice.Term) bool { return term.Label == "Bardic Inspiration" }) {
		t.Errorf("unused offered bonus applied: %s %v", b.Expression, b.Spent)
	}
	used := attack
	used.Use = []string{"effect:bardic"}
	b := build(t, used, sit)
	if !slices.ContainsFunc(b.Expression, func(term dice.Term) bool { return term.Label == "Bardic Inspiration" && term.Sides == 8 }) {
		t.Errorf("used bonus missing: %s", b.Expression)
	}
	if !slices.Equal(b.Spent, []uuid.UUID{dieID}) {
		t.Errorf("spent %v, want the die's effect", b.Spent)
	}
}

func TestSkipHelpsOnlyUnlessDM(t *testing.T) {
	sit := Situation{Bonuses: []Bonus{bless, bane}}
	r := attack
	r.Skip = []string{"effect:bless", "effect:bane"}
	b := build(t, r, sit)
	if got := b.Expression.String(); got != "1d20 + 3[Str modifier] + 2[Proficiency bonus] - 1d4[Bane]" {
		t.Errorf("player: %q (a player skips Bless, not Bane)", got)
	}
	if !slices.Equal(b.Skipped, []string{"Bless"}) {
		t.Errorf("skipped %v", b.Skipped)
	}
	r.DM = true
	if got := build(t, r, sit).Expression.String(); got != "1d20 + 3[Str modifier] + 2[Proficiency bonus]" {
		t.Errorf("DM: %q", got)
	}
}

func TestModesCombine(t *testing.T) {
	for _, c := range []struct {
		name    string
		r       Request
		sit     Situation
		mode    string
		reasons []string
	}{
		{"poisoned", attack, Situation{Modes: []ModeSource{poisoned}}, dice.Disadvantage, []string{"Disadvantage: Poisoned"}},
		{"next roll cancels it", Request{Kind: KindAttack, Attack: "Longsword", Mode: dice.Advantage}, Situation{Modes: []ModeSource{poisoned}},
			dice.Normal, []string{"Advantage and disadvantage cancel out: Next roll, Poisoned"}},
		{"frightened by default", attack, Situation{Modes: []ModeSource{frightened}}, dice.Disadvantage, []string{"Disadvantage: Frightened"}},
		{"frightened skipped by the player", Request{Kind: KindAttack, Attack: "Longsword", Skip: []string{"condition:frightened"}}, Situation{Modes: []ModeSource{frightened}},
			dice.Normal, nil},
		{"poisoned isn't the player's to skip", Request{Kind: KindAttack, Attack: "Longsword", Skip: []string{"condition:poisoned"}}, Situation{Modes: []ModeSource{poisoned}},
			dice.Disadvantage, []string{"Disadvantage: Poisoned"}},
		{"poisoned isn't on saves", Request{Kind: KindSave, Ability: "wis"}, Situation{Modes: []ModeSource{poisoned}}, dice.Normal, nil},
	} {
		b := build(t, c.r, c.sit)
		if b.Mode != c.mode || !slices.Equal(b.ModeReasons, c.reasons) {
			t.Errorf("%s: %s %v, want %s %v", c.name, b.Mode, b.ModeReasons, c.mode, c.reasons)
		}
	}
}

// Initiative is a Dexterity check: what's on ability checks counts (Poisoned).
func TestInitiativeIsADexterityCheck(t *testing.T) {
	b := build(t, Request{Kind: KindInitiative}, Situation{Modes: []ModeSource{poisoned}})
	if b.Purpose != "Initiative" || b.Mode != dice.Disadvantage {
		t.Errorf("%q %s, want Initiative with disadvantage", b.Purpose, b.Mode)
	}
}

// Paralyzed fails a Wisdom save here (the test's row): nothing to roll, unless a DM skips it.
func TestAutoFail(t *testing.T) {
	r := Request{Kind: KindSave, Ability: "wis"}
	if b := build(t, r, Situation{Modes: []ModeSource{paralyzed}}); b.AutoFail != "Paralyzed" {
		t.Errorf("auto fail %q, want Paralyzed", b.AutoFail)
	}
	r.Skip = []string{"condition:paralyzed:fail"}
	if b := build(t, r, Situation{Modes: []ModeSource{paralyzed}}); b.AutoFail != "Paralyzed" {
		t.Errorf("a player skipped it: %q", b.AutoFail)
	}
	r.DM = true
	if b := build(t, r, Situation{Modes: []ModeSource{paralyzed}}); b.AutoFail != "" || !slices.Equal(b.Skipped, []string{"Paralyzed"}) {
		t.Errorf("a DM's skip: %q %v", b.AutoFail, b.Skipped)
	}
}

func TestCriticalDoublesDamageBonusDice(t *testing.T) {
	hex := Bonus{Key: "effect:hex", Label: "Hex", Die: "1d6", On: []string{"damage"}, Apply: ApplyAlways}
	r := Request{Kind: KindDamage, Attack: "Longsword", Critical: true}
	if got := build(t, r, Situation{Bonuses: []Bonus{hex}}).Expression.String(); got != "2d8[slashing] + 3[STR] + 2d6[Hex]" {
		t.Errorf("%q", got)
	}
}

func TestSkippedSituationalModeIsNamed(t *testing.T) {
	r := Request{Kind: KindAttack, Attack: "Longsword", Skip: []string{"condition:frightened"}}
	if b := build(t, r, Situation{Modes: []ModeSource{frightened}}); !slices.Equal(b.Skipped, []string{"Frightened"}) {
		t.Errorf("skipped %v, want Frightened (the card says it, so the DM sees it)", b.Skipped)
	}
}

func TestUnusedOfferedBonusesAreOptional(t *testing.T) {
	b := build(t, attack, Situation{Bonuses: []Bonus{bless, bard}})
	if len(b.Optional) != 1 || b.Optional[0].Key != "effect:bardic" {
		t.Errorf("optional %v, want the Bardic Inspiration die", b.Optional)
	}
	used := attack
	used.Use = []string{"effect:bardic"}
	if b := build(t, used, Situation{Bonuses: []Bonus{bard}}); len(b.Optional) != 0 {
		t.Errorf("used, still optional: %v", b.Optional)
	}
}
