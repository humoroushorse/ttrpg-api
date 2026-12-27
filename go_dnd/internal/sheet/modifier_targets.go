package sheet

import (
	"slices"
	"strings"
)

// A character modifier's target takes a roll's name where there is a roll (saving_throw:dex,
// ability_check:stealth, attack:melee, as the atoms' `on`) and a number's otherwise (ability:str, speed:walk, hp:max).

var (
	numberOps     = []string{"add", "set", "min"}
	rollOps       = []string{"add", "set", "min", "adv", "disadv"}
	passiveSkills = []string{"perception", "investigation", "insight"}
	speedKinds    = []string{"walk", "fly", "swim", "climb", "burrow"}
	senseKinds    = []string{"darkvision", "blindsight", "tremorsense", "truesight"}
)

// ModifierOps are the ops the sheet applies to a modifier's target; none for a target it doesn't know.
func ModifierOps(target string) []string {
	kind, code, _ := strings.Cut(target, ":")
	switch {
	case target == "ac":
		return slices.Concat(numberOps, []string{"base"})
	case target == "defense": // the value is the damage type
		return []string{"resist", "immune", "vuln"}
	case target == "hp:per_level":
		return []string{"add"}
	case slices.Contains([]string{"initiative", "saving_throw", "spell:attack", "attack:melee", "attack:ranged"}, target),
		kind == "saving_throw" && slices.Contains(Abilities, code),
		kind == "ability_check" && SkillAbility[code] != "":
		return rollOps
	case target == "hp:max", target == "spell:dc",
		kind == "ability" && slices.Contains(Abilities, code),
		kind == "passive" && slices.Contains(passiveSkills, code),
		kind == "speed" && slices.Contains(speedKinds, code),
		kind == "sense" && slices.Contains(senseKinds, code):
		return numberOps
	}
	return nil
}
