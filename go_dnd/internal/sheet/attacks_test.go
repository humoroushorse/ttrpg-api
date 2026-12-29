package sheet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// The dwarf fighter's longsword and dagger with True Strike and Shillelagh switched on: True Strike changes every
// weapon (the best of Int, Wis and Cha for a fighter, radiant offered, 1d6 radiant from level 5, a note that it's the
// action); Shillelagh changes neither (no club or quarterstaff).
func TestAttackVariants(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(fixturesDir, "dwarf_fighter.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	snap := f.Snapshot
	snap.AlwaysOn = []AlwaysOnSpell{
		{Name: "True Strike", Effects: []Effect{{Type: "attack_variant", UseSpellcasting: true,
			DamageTypes: []string{"radiant"}, DamageType: "radiant", Action: "action",
			ExtraDamage: map[string]string{"5": "1d6", "11": "2d6", "17": "3d6"}}}},
		{Name: "Shillelagh", Effects: []Effect{{Type: "attack_variant", Weapons: []string{"club", "quarterstaff"},
			UseSpellcasting: true, DamageDie: map[string]string{"1": "1d8", "5": "1d10"}}}},
	}
	for _, level := range []int{1, 5} {
		snap.Level = level
		sh := Compute(snap)
		var sword *Attack
		for i := range sh.Attacks {
			if strings.HasPrefix(sh.Attacks[i].Name, "Longsword") {
				sword = &sh.Attacks[i]
			}
		}
		if sword == nil {
			t.Fatalf("level %d: no longsword in %v", level, sh.Attacks)
		}
		if sword.Name != "Longsword (True Strike)" || sword.Variant != "True Strike" || sword.Note == "" {
			t.Errorf("level %d: %q variant %q note %q", level, sword.Name, sword.Variant, sword.Note)
		}
		if sword.Ability == "str" || sword.DamageRoll.Ability != sword.Ability {
			t.Errorf("level %d: ability %s, damage %s", level, sword.Ability, sword.DamageRoll.Ability)
		}
		if len(sword.DamageRoll.Types) != 1 || sword.DamageRoll.Types[0] != "radiant" || sword.DamageRoll.Type != "slashing" {
			t.Errorf("level %d: types %s + %v", level, sword.DamageRoll.Type, sword.DamageRoll.Types)
		}
		extra := len(sword.DamageRoll.Extra) == 1 && sword.DamageRoll.Extra[0].Dice == "1d6"
		if (level >= 5) != extra {
			t.Errorf("level %d: extra %v", level, sword.DamageRoll.Extra)
		}
		if sword.DamageRoll.Dice != "1d8" || sword.DamageRoll.Versatile != "1d10" {
			t.Errorf("level %d: Shillelagh changed the longsword: %+v", level, sword.DamageRoll)
		}
	}
}

// Each attack keeps its key whatever changes it, and its damage can be built with the spells its to-hit had: True
// Strike switched off since stays on it, switched on since stays off.
func TestAttackKeysAndVariants(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(fixturesDir, "dwarf_fighter.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	snap := f.Snapshot
	for i := range snap.Items {
		snap.Items[i].ID = uuid.New()
	}
	trueStrike := AlwaysOnSpell{SpellID: uuid.New(), Name: "True Strike", Effects: []Effect{{Type: "attack_variant",
		UseSpellcasting: true, DamageTypes: []string{"radiant"}, DamageType: "radiant"}}}
	guidance := AlwaysOnSpell{SpellID: uuid.New(), Name: "Guidance", Effects: []Effect{{Type: "roll_bonus", Die: "1d4"}}}
	sword := func(sh Sheet) Attack {
		t.Helper()
		for _, a := range sh.Attacks {
			if strings.HasPrefix(a.Name, "Longsword") {
				return a
			}
		}
		t.Fatalf("no longsword in %v", sh.Attacks)
		return Attack{}
	}
	plain := sword(Compute(snap))
	snap.AlwaysOn = []AlwaysOnSpell{guidance, trueStrike}
	changed := sword(Compute(snap))
	if plain.Key == "" || !strings.HasPrefix(plain.Key, "item:") || changed.Key != plain.Key {
		t.Errorf("the key: %q, with True Strike %q", plain.Key, changed.Key)
	}
	if len(changed.VariantSpells) != 1 || changed.VariantSpells[0] != trueStrike.SpellID || plain.VariantSpells != nil {
		t.Errorf("variant spells %v, without %v", changed.VariantSpells, plain.VariantSpells)
	}
	if attacks := Compute(snap).Attacks; attacks[len(attacks)-1].Key != UnarmedKey {
		t.Errorf("the unarmed strike's key %q", attacks[len(attacks)-1].Key)
	}
	// switched off since the to-hit (none recorded): plain; Guidance stays
	off := snap.WithVariants([]AlwaysOnSpell{})
	if got := sword(Compute(off)); got.Name != "Longsword" || got.Variant != "" {
		t.Errorf("no variants: %q %q", got.Name, got.Variant)
	}
	if len(off.AlwaysOn[0].Effects) != 1 || len(snap.AlwaysOn[1].Effects) != 1 {
		t.Errorf("Guidance kept, the snapshot untouched: %+v, %+v", off.AlwaysOn, snap.AlwaysOn)
	}
	// on at the to-hit, off now
	snap.AlwaysOn = nil
	if got := sword(Compute(snap.WithVariants([]AlwaysOnSpell{trueStrike}))); got.Name != "Longsword (True Strike)" {
		t.Errorf("True Strike recorded: %q", got.Name)
	}
}

func TestByLevel(t *testing.T) {
	dice := map[string]string{"1": "1d8", "5": "1d10", "11": "1d12", "17": "2d6"}
	for level, want := range map[int]string{1: "1d8", 4: "1d8", 5: "1d10", 16: "1d12", 20: "2d6"} {
		if got := byLevel(dice, level); got != want {
			t.Errorf("level %d: %s, want %s", level, got, want)
		}
	}
	if got := byLevel(map[string]string{"5": "1d6"}, 4); got != "" {
		t.Errorf("below every level: %q", got)
	}
}

// An attack variant fits by whole words of the catalog's name: a renamed quarterstaff is one, a greatclub isn't a club.
func TestVariantFits(t *testing.T) {
	shillelagh := Effect{Type: "attack_variant", Weapons: []string{"club", "quarterstaff"}}
	for _, c := range []struct {
		weapon string
		fits   bool
	}{
		{"Quarterstaff", true},
		{"Club +1", true},
		{"Greatclub", false},
		{"Light Hammer", false},
	} {
		if got := variantFits(shillelagh, c.weapon); got != c.fits {
			t.Errorf("%s: fits %v, want %v", c.weapon, got, c.fits)
		}
	}
	if !variantFits(Effect{Type: "attack_variant", Weapons: []string{"light crossbow"}}, "Light Crossbow") {
		t.Error("a two-word weapon doesn't fit its own name")
	}
	if !variantFits(Effect{Type: "attack_variant"}, "Greatclub") {
		t.Error("a variant with no weapons fits every weapon")
	}
}
