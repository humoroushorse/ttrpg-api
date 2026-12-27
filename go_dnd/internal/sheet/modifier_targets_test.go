package sheet

import (
	"encoding/json"
	"slices"
	"testing"
)

// A stat combines its modifiers in one order whatever the rows' order: the highest set, then every add, then min.
func TestApplyModifiersOrder(t *testing.T) {
	modifier := func(label, op string, value int) Modifier {
		raw, _ := json.Marshal(value)
		return Modifier{Label: label, Target: "ability:str", Op: op, Value: raw, Active: true}
	}
	rows := []Modifier{
		modifier("Curse", "add", -2),
		modifier("Belt", "set", 21),
		modifier("Headband", "set", 19),
		modifier("Gauntlets", "min", 19),
		modifier("Blessing", "add", 1),
	}
	for name, list := range map[string][]Modifier{"as added": rows, "reversed": reversed(rows)} {
		c := &computer{modifiers: list}
		st := Stat{}
		st.add("Score", "base", 15, "")
		c.applyModifiers(&st, "ability:str")
		if st.Value != 20 { // 21, -2, +1; the Gauntlets' 19 is already met
			t.Errorf("%s: value %d, want 20 (%+v)", name, st.Value, st.Contributions)
		}
		if len(st.Inactive) != 2 {
			t.Errorf("%s: inactive %+v, want the Headband's lower set and the Gauntlets", name, st.Inactive)
		}
	}
}

func reversed(list []Modifier) []Modifier {
	out := slices.Clone(list)
	slices.Reverse(out)
	return out
}

func TestModifierOps(t *testing.T) {
	cases := map[string][]string{
		"saving_throw:dex":      rollOps,
		"ability_check:stealth": rollOps,
		"attack:melee":          rollOps,
		"ability:str":           numberOps,
		"speed:fly":             numberOps,
		"ac":                    {"add", "set", "min", "base"},
		"defense":               {"resist", "immune", "vuln"},
		"save.dex":              nil, // the old name
		"ability_check:dex":     nil, // not a skill
	}
	for target, want := range cases {
		if got := ModifierOps(target); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", target, got, want)
		}
	}
}
