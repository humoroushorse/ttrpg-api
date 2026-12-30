package sheetroll

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheet"
)

func stat(value int, contributions ...sheet.Contribution) sheet.Stat {
	return sheet.Stat{Value: value, Contributions: contributions}
}

// the longsword's attack key, as the sheet gives it (item:<character_item id>)
const swordKey = "item:6f1d2c3b-4a5e-4f60-8172-93a4b5c6d7e8"

func testSheet() sheet.Sheet {
	longsword := sheet.Attack{Key: swordKey, Name: "Longsword", Kind: "melee", Ability: "str",
		Bonus:      stat(5, sheet.Contribution{Source: "Str modifier", Op: "base", Value: 3}, sheet.Contribution{Source: "Proficiency bonus", Op: "add", Value: 2}),
		Damage:     "1d8+3 Slashing",
		DamageRoll: sheet.DamageRoll{Dice: "1d8", Bonus: 3, Ability: "str", Type: "slashing", Versatile: "1d10"}}
	unarmed := sheet.Attack{Key: sheet.UnarmedKey, Name: "Unarmed Strike", Ability: "str", Bonus: stat(5),
		DamageRoll: sheet.DamageRoll{Flat: 1, Bonus: 3, Ability: "str", Type: "bludgeoning"}}
	return sheet.Sheet{
		Attacks: []sheet.Attack{longsword, unarmed},
		Abilities: map[string]sheet.Ability{"wis": {Modifier: -1,
			Check: stat(-1, sheet.Contribution{Source: "Wisdom modifier", Op: "base", Value: -1})}},
		SavingThrows: map[string]sheet.Save{"wis": {Stat: stat(1, sheet.Contribution{Source: "Wis modifier", Op: "base", Value: -1}, sheet.Contribution{Source: "Proficiency bonus", Op: "add", Value: 2})}},
		Skills: map[string]sheet.Skill{"sleight_of_hand": {Stat: stat(7,
			sheet.Contribution{Source: "Dex modifier", Op: "base", Value: 3},
			sheet.Contribution{Source: "Expertise", Op: "set", Value: 7})}},
	}
}

// rollAll rolls every die as its highest face.
func rollAll(t *testing.T, b Built) (dice.Expression, int) {
	t.Helper()
	rolled, total, err := dice.Roll(b.Expression, dice.Normal, func(sides int) int { return sides })
	if err != nil {
		t.Fatal(err)
	}
	return rolled, total
}

func TestAttackLabelsEachTermAndOffersDamage(t *testing.T) {
	b, err := Build(testSheet(), Request{Kind: KindAttack, Attack: swordKey})
	if err != nil {
		t.Fatal(err)
	}
	if b.Purpose != "Longsword attack" {
		t.Errorf("purpose %q", b.Purpose)
	}
	if got := b.Expression.String(); got != "1d20 + 3[Str modifier] + 2[Proficiency bonus]" {
		t.Errorf("expression %q", got)
	}
	if b.Damage == nil || b.Damage.Key != swordKey || b.Damage.Attack != "Longsword" || !b.Damage.Versatile ||
		b.Damage.Variants != nil {
		t.Errorf("damage offer %+v", b.Damage)
	}
	if _, total := rollAll(t, b); total != 25 {
		t.Errorf("total %d, want 25", total)
	}
}

func TestDamage(t *testing.T) {
	for _, c := range []struct {
		name    string
		request Request
		purpose string
		want    string
		total   int
	}{
		{"one-handed", Request{Kind: KindDamage, Attack: swordKey}, "Longsword damage", "1d8[slashing] + 3[STR]", 11},
		{"two-handed", Request{Kind: KindDamage, Attack: swordKey, Grip: GripTwoHanded}, "Longsword damage (two-handed)", "1d10[slashing] + 3[STR]", 13},
		{"critical doubles the dice, not the modifier", Request{Kind: KindDamage, Attack: swordKey, Critical: true}, "Longsword damage, critical hit", "2d8[slashing] + 3[STR]", 19},
		{"a fixed amount", Request{Kind: KindDamage, Attack: sheet.UnarmedKey}, "Unarmed Strike damage", "1[bludgeoning] + 3[STR]", 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, err := Build(testSheet(), c.request)
			if err != nil {
				t.Fatal(err)
			}
			if b.Purpose != c.purpose || b.Expression.String() != c.want {
				t.Errorf("got %q %q, want %q %q", b.Purpose, b.Expression.String(), c.purpose, c.want)
			}
			if _, total := rollAll(t, b); total != c.total {
				t.Errorf("total %d, want %d", total, c.total)
			}
		})
	}
}

func TestSavesChecksAndSkills(t *testing.T) {
	for _, c := range []struct {
		request Request
		purpose string
		want    string
	}{
		{Request{Kind: KindSave, Ability: "wis"}, "Wisdom save", "1d20 - 1[Wis modifier] + 2[Proficiency bonus]"},
		{Request{Kind: KindCheck, Ability: "wis"}, "Wisdom check", "1d20 - 1[Wisdom modifier]"},
		// a set (expertise here) doesn't add up term by term: one term keeps the sheet's total
		{Request{Kind: KindSkill, Skill: "sleight_of_hand"}, "Sleight of Hand check", "1d20 + 7[Bonus]"},
	} {
		b, err := Build(testSheet(), c.request)
		if err != nil {
			t.Fatal(err)
		}
		if b.Purpose != c.purpose || b.Expression.String() != c.want || b.Damage != nil {
			t.Errorf("got %q %q %+v, want %q %q", b.Purpose, b.Expression.String(), b.Damage, c.purpose, c.want)
		}
	}
}

func TestRefusals(t *testing.T) {
	for _, r := range []Request{
		{Kind: KindAttack, Attack: "Greatsword"},
		{Kind: KindDamage, Attack: sheet.UnarmedKey, Grip: GripTwoHanded},
		{Kind: KindDamage, Attack: swordKey, Grip: "sideways"},
		{Kind: KindSave, Ability: "luck"},
		{Kind: KindSkill, Skill: "cooking"},
		{Kind: "juggling"},
	} {
		if _, err := Build(testSheet(), r); err == nil {
			t.Errorf("%+v: no error", r)
		}
	}
}

// True Strike's row: the weapon's type or radiant, the extra radiant die doubled on a critical hit too.
func TestVariantDamage(t *testing.T) {
	s := testSheet()
	trueStrike := uuid.MustParse("0a1b2c3d-4e5f-4061-8273-8495a6b7c8d9")
	s.Attacks[0] = sheet.Attack{Key: swordKey, Name: "Longsword (True Strike)", Ability: "wis", Bonus: stat(5),
		VariantSpells: []uuid.UUID{trueStrike},
		DamageRoll: sheet.DamageRoll{Dice: "1d8", Bonus: 3, Ability: "wis", Type: "slashing", Types: []string{"radiant"},
			Extra: []sheet.ExtraDamage{{Dice: "1d6", Type: "radiant", Source: "True Strike"}}}}
	attack, err := Build(s, Request{Kind: KindAttack, Attack: swordKey})
	if err != nil {
		t.Fatal(err)
	}
	if d := attack.Damage; d == nil || len(d.Types) != 2 || d.Types[0] != "slashing" || d.Types[1] != "radiant" ||
		d.Key != swordKey || d.Attack != "Longsword (True Strike)" || len(d.Variants) != 1 || d.Variants[0] != trueStrike {
		t.Errorf("damage offer: the key, the name, the types and True Strike %+v", attack.Damage)
	}
	for _, c := range []struct {
		name    string
		request Request
		want    string
	}{
		{"the weapon's type", Request{Kind: KindDamage, Attack: swordKey},
			"1d8[slashing] + 3[WIS] + 1d6[radiant (True Strike)]"},
		{"radiant, critical", Request{Kind: KindDamage, Attack: swordKey, DamageType: "radiant", Critical: true},
			"2d8[radiant] + 3[WIS] + 2d6[radiant (True Strike)]"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, err := Build(s, c.request)
			if err != nil {
				t.Fatal(err)
			}
			if got := b.Expression.String(); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	b, err := Build(s, Request{Kind: KindDamage, Attack: swordKey})
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, term := range b.Expression {
		types = append(types, term.DamageType)
	}
	if want := []string{"slashing", "slashing", "radiant"}; !slices.Equal(types, want) {
		t.Errorf("each part's type %v, want %v: the modifier takes the weapon's", types, want)
	}
	if _, err := Build(s, Request{Kind: KindDamage, Attack: swordKey, DamageType: "fire"}); err == nil {
		t.Error("fire: want a 422")
	}
}

func TestFindAttack(t *testing.T) {
	s := testSheet()
	// an attack card from before keys names its attack
	for _, ref := range []string{swordKey, "Longsword"} {
		if a, err := findAttack(s, ref, ""); err != nil || a.Key != swordKey {
			t.Errorf("%s: %+v %v", ref, a, err)
		}
	}
	// the weapon unequipped since its to-hit: the card's name says which
	_, err := findAttack(s, "item:00000000-0000-4000-8000-000000000000", "Dagger")
	if err == nil || !strings.Contains(err.Error(), "Dagger isn't equipped now") {
		t.Errorf("a weapon gone: %v", err)
	}
}
