package sheetroll

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
)

var (
	bless = Bonus{Key: "effect:bless", Label: "Bless", Die: "1d4", On: []string{"attack", "saving_throw"}, Apply: ApplyAlways}
	bane  = Bonus{Key: "effect:bane", Label: "Bane", Die: "-1d4", On: []string{"attack", "saving_throw"}, Apply: ApplyAlways}
	dieID = uuid.New()
	bard  = Bonus{Key: "effect:bardic", Label: "Bardic Inspiration", Die: "1d8", On: []string{"attack", "ability_check", "saving_throw"},
		Apply: ApplyOffered, Once: true, EffectID: &dieID}
	poisoned   = ModeSource{Key: "condition:poisoned", Label: "Poisoned", Mode: dice.Disadvantage, On: []string{"attack", "ability_check"}}
	frightened = ModeSource{Key: "condition:frightened", Label: "Frightened", Mode: dice.Disadvantage, On: []string{"attack", "ability_check"}, Situational: true}
)

var attack = Request{Kind: KindAttack, Attack: "Longsword"}

func build(t *testing.T, r Request, sit Situation) Built {
	t.Helper()
	b, err := Build(testSheet(), r, sit)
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
		{"2014 exhaustion 1: checks", Request{Kind: KindCheck, Ability: "wis"}, Situation{Exhaustion: 1, Edition: 2014}, dice.Disadvantage, []string{"Disadvantage: Exhaustion"}},
		{"2014 exhaustion 1: not attacks", attack, Situation{Exhaustion: 1, Edition: 2014}, dice.Normal, nil},
		{"2014 exhaustion 3: attacks", attack, Situation{Exhaustion: 3, Edition: 2014}, dice.Disadvantage, []string{"Disadvantage: Exhaustion"}},
	} {
		b := build(t, c.r, c.sit)
		if b.Mode != c.mode || !slices.Equal(b.ModeReasons, c.reasons) {
			t.Errorf("%s: %s %v, want %s %v", c.name, b.Mode, b.ModeReasons, c.mode, c.reasons)
		}
	}
}

// A DM's skip of 2014 exhaustion is named only on a roll exhaustion would have changed.
func TestExhaustion2014SkipNamedOnlyWhereItApplies(t *testing.T) {
	sit := Situation{Exhaustion: 1, Edition: 2014}
	r := Request{Kind: KindAttack, Attack: "Longsword", Skip: []string{"exhaustion"}, DM: true}
	if b := build(t, r, sit); len(b.Skipped) != 0 {
		t.Errorf("attack at level 1: skipped %v, want nothing (exhaustion 1 is checks only)", b.Skipped)
	}
	r = Request{Kind: KindCheck, Ability: "wis", Skip: []string{"exhaustion"}, DM: true}
	if b := build(t, r, sit); !slices.Equal(b.Skipped, []string{"Exhaustion"}) || b.Mode != dice.Normal {
		t.Errorf("check: skipped %v mode %s, want Exhaustion skipped and a normal roll", b.Skipped, b.Mode)
	}
}

// Initiative is a Dexterity check: what's on ability checks counts (Poisoned, 2024 exhaustion).
func TestInitiativeIsADexterityCheck(t *testing.T) {
	r := Request{Kind: KindInitiative}
	b := build(t, r, Situation{Modes: []ModeSource{poisoned}, Exhaustion: 1, Edition: 2024})
	if b.Purpose != "Initiative" || b.Mode != dice.Disadvantage {
		t.Errorf("%q %s, want Initiative with disadvantage", b.Purpose, b.Mode)
	}
	if got := b.Expression[len(b.Expression)-1]; got.Label != "Exhaustion" {
		t.Errorf("last term %+v, want Exhaustion's -2", got)
	}
}

func TestExhaustion2024TakesTwoPerLevel(t *testing.T) {
	b := build(t, Request{Kind: KindSave, Ability: "wis"}, Situation{Exhaustion: 2, Edition: 2024})
	if got := b.Expression.String(); got != "1d20 - 1[Wis modifier] + 2[Proficiency bonus] - 4[Exhaustion]" {
		t.Errorf("%q", got)
	}
	if got := build(t, Request{Kind: KindDamage, Attack: "Longsword"}, Situation{Exhaustion: 2, Edition: 2024}).Expression.String(); got != "1d8[slashing] + 3[STR]" {
		t.Errorf("damage isn't a d20 test: %q", got)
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
