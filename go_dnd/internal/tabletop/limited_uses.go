package tabletop

import (
	"regexp"
	"strconv"
	"strings"
)

// Limited uses (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited uses"): what a character can do only so
// often between rests. Class resources come from the class table (2024) or a table written here (2014, whose class
// tables aren't in the catalog); features, traits and feats from their text; granted spells from their uses
// ("1/long rest"). How many are used is the campaign's play state (uses_used); rests give them back.

// What a short rest gives back of a limited use; a long rest gives back every one.
const (
	RegainAll  = "all"
	RegainOne  = "one"
	RegainNone = "none"
)

// LimitedUse is one of a character's limited uses (VttLimitedUse).
type LimitedUse struct {
	Key              string `json:"key"`
	Name             string `json:"name"`
	Source           string `json:"source,omitempty"`
	Max              int    `json:"max"`
	Used             int    `json:"used"`
	ShortRestRegains string `json:"short_rest_regains"`
	Pool             bool   `json:"pool"`
}

// classResource is a class's resource: its class table column (2024) or its count by level (2014), and the features
// that spend it, whose entries point at it.
type classResource struct {
	code, name, class string
	column            string
	byLevel           func(level int) int
	shortRest         string
	pool              bool
	features          []string
}

// from is a count that starts at a level: from(2, n) is 0 below level 2.
func from(start int, count func(level int) int) func(int) int {
	return func(level int) int {
		if level < start {
			return 0
		}
		return count(level)
	}
}

// steps is a count by the levels it changes at: steps(2, 1, 6, 2) is 1 from level 2 and 2 from level 6.
func steps(pairs ...int) func(int) int {
	return func(level int) int {
		n := 0
		for i := 0; i+1 < len(pairs); i += 2 {
			if level >= pairs[i] {
				n = pairs[i+1]
			}
		}
		return n
	}
}

func levelCount(level int) int { return level }

var classResources = map[int][]classResource{
	2024: {
		{code: "rages", name: "Rage", class: "barbarian", column: "Rages", shortRest: RegainOne, features: []string{"Rage"}},
		{code: "channel_divinity", name: "Channel Divinity", class: "cleric", column: "Channel Divinity", shortRest: RegainOne,
			features: []string{"Channel Divinity"}},
		{code: "channel_divinity", name: "Channel Divinity", class: "paladin", column: "Channel Divinity", shortRest: RegainOne,
			features: []string{"Channel Divinity"}},
		{code: "wild_shape", name: "Wild Shape", class: "druid", column: "Wild Shape", shortRest: RegainOne,
			features: []string{"Wild Shape"}},
		{code: "second_wind", name: "Second Wind", class: "fighter", column: "Second Wind", shortRest: RegainOne,
			features: []string{"Second Wind"}},
		{code: "focus_points", name: "Focus Points", class: "monk", column: "Focus Points", shortRest: RegainAll, pool: true,
			features: []string{"Monk's Focus"}},
		{code: "sorcery_points", name: "Sorcery Points", class: "sorcerer", column: "Sorcery Points", shortRest: RegainNone,
			pool: true, features: []string{"Font of Magic"}},
	},
	2014: {
		// 20th level's Rages are unlimited: 0, not tracked
		{code: "rages", name: "Rage", class: "barbarian", byLevel: steps(1, 2, 3, 3, 6, 4, 12, 5, 17, 6, 20, 0),
			shortRest: RegainNone, features: []string{"Rage"}},
		{code: "channel_divinity", name: "Channel Divinity", class: "cleric", byLevel: steps(2, 1, 6, 2, 18, 3),
			shortRest: RegainAll, features: []string{"Channel Divinity"}},
		{code: "channel_divinity", name: "Channel Divinity", class: "paladin", byLevel: steps(3, 1), shortRest: RegainAll,
			features: []string{"Channel Divinity"}},
		{code: "wild_shape", name: "Wild Shape", class: "druid", byLevel: steps(2, 2, 20, 0), shortRest: RegainAll,
			features: []string{"Wild Shape"}},
		{code: "second_wind", name: "Second Wind", class: "fighter", byLevel: steps(1, 1), shortRest: RegainAll,
			features: []string{"Second Wind"}},
		{code: "ki", name: "Ki Points", class: "monk", byLevel: from(2, levelCount), shortRest: RegainAll, pool: true,
			features: []string{"Ki"}},
		{code: "sorcery_points", name: "Sorcery Points", class: "sorcerer", byLevel: from(2, levelCount),
			shortRest: RegainNone, pool: true, features: []string{"Font of Magic"}},
	},
}

// countOf reads a class table cell: a number, or text that starts with one ("2", "3 uses").
func countOf(cell any) int {
	switch v := cell.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		digits := strings.TrimSpace(v)
		if end := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' }); end >= 0 {
			digits = digits[:end]
		}
		n, _ := strconv.Atoi(digits)
		return n
	}
	return 0
}

// resourceUses is the character's class resources, and the features each one stands for (by lowercase name).
func resourceUses(have CharacterSpells) ([]LimitedUse, map[string]string) {
	var out []LimitedUse
	byFeature := map[string]string{}
	edition := have.Year
	if edition != 2014 {
		edition = 2024
	}
	for _, r := range classResources[edition] {
		if r.class != have.Class {
			continue
		}
		n := 0
		if r.byLevel != nil {
			n = r.byLevel(have.Level)
		} else {
			n = countOf(have.ClassTable[r.column])
		}
		if n <= 0 {
			continue
		}
		key := "resource:" + r.code
		out = append(out, LimitedUse{Key: key, Name: r.name, Source: have.ClassName, Max: n,
			ShortRestRegains: r.shortRest, Pool: r.pool})
		for _, f := range r.features {
			byFeature[strings.ToLower(f)] = key
		}
	}
	if have.Class == "bard" && have.Level >= 1 {
		// Charisma modifier uses, at least one; Font of Inspiration (level 5) gives them back on a short rest
		short := RegainNone
		if have.Level >= 5 {
			short = RegainAll
		}
		key := "resource:bardic_inspiration"
		out = append(out, LimitedUse{Key: key, Name: "Bardic Inspiration", Source: have.ClassName,
			Max: max(1, have.Modifiers["cha"]), ShortRestRegains: short})
		byFeature["bardic inspiration"] = key
	}
	return out, byFeature
}

var (
	abilityCodes = map[string]string{"strength": "str", "dexterity": "dex", "constitution": "con",
		"intelligence": "int", "wisdom": "wis", "charisma": "cha"}
	timesProficiency = regexp.MustCompile(`(?i)a number of ([a-z' ]{1,30}?) equal to (?:twice )?your proficiency bonus`)
	timesModifier    = regexp.MustCompile(`(?i)a number of ([a-z' ]{1,30}?) equal to your (strength|dexterity|constitution|intelligence|wisdom|charisma) modifier`)
	onceThenRest     = regexp.MustCompile(`(?i)(once you (?:use|do so|have used|cast|expend)|you can't (?:use|do|cast) (?:it|this|so|that)[a-z ]{0,30} again until|can do so only once|once per (?:short|long) rest)`)
	restPhrase       = regexp.MustCompile(`(?i)finish(?:es)? a (short or long|long or short|short|long) rest`)
)

// textLimit is a feature's, trait's or feat's limited uses as its text says: "a number of times equal to your
// Proficiency Bonus", "... your Charisma modifier", or once until a rest; and what a short rest gives back. False
// when the text names no limit, or no rest that resets it.
func textLimit(text string, proficiency int, modifiers map[string]int) (LimitedUse, bool) {
	rest := restPhrase.FindStringSubmatch(text)
	if rest == nil {
		return LimitedUse{}, false
	}
	short := RegainNone
	if !strings.EqualFold(rest[1], "long") {
		short = RegainAll
	}
	if m := timesProficiency.FindStringSubmatch(text); m != nil {
		n := proficiency
		if strings.Contains(strings.ToLower(m[0]), "twice") {
			n *= 2
		}
		return LimitedUse{Max: max(1, n), ShortRestRegains: short, Pool: strings.Contains(strings.ToLower(m[1]), "point")}, true
	}
	if m := timesModifier.FindStringSubmatch(text); m != nil {
		n := modifiers[abilityCodes[strings.ToLower(m[2])]]
		return LimitedUse{Max: max(1, n), ShortRestRegains: short, Pool: strings.Contains(strings.ToLower(m[1]), "point")}, true
	}
	if onceThenRest.MatchString(text) {
		return LimitedUse{Max: 1, ShortRestRegains: short}, true
	}
	return LimitedUse{}, false
}

// grantedUses reads a granted spell's uses: "1/long rest", "PB/long rest".
func grantedUses(uses string, proficiency int) (int, string, bool) {
	count, rest, ok := strings.Cut(strings.ToLower(strings.TrimSpace(uses)), "/")
	if !ok {
		return 0, "", false
	}
	n := proficiency
	if count != "pb" {
		var err error
		if n, err = strconv.Atoi(count); err != nil {
			return 0, "", false
		}
	}
	short := RegainNone
	if strings.Contains(rest, "short") {
		short = RegainAll
	}
	return n, short, n > 0
}

var slugWords = regexp.MustCompile(`[-_ ]+`)

// titleOf is a slug or a lowercase name as a title: misty-step → Misty Step.
func titleOf(slug string) string {
	words := slugWords.Split(strings.TrimSpace(slug), -1)
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// limitedUses is everything the character can do only so often, with how many are used (used, by key; nil: none),
// and the entries' keys by what they stand for: a feature's or feat's entry key, a resource's features.
func limitedUses(have CharacterSpells, used map[string]int16) ([]LimitedUse, map[string]string) {
	out, byFeature := resourceUses(have)
	byEntry := map[string]string{}
	seen := map[string]bool{}
	for _, u := range out {
		seen[u.Key] = true
	}
	add := func(u LimitedUse) {
		if seen[u.Key] {
			return
		}
		seen[u.Key] = true
		out = append(out, u)
	}
	features := func(kind string, list []CharacterFeature) {
		for _, f := range list {
			entryKey := kind + ":" + slugOf(f.Name)
			if key, ok := byFeature[strings.ToLower(f.Name)]; ok {
				byEntry[entryKey] = key
				continue
			}
			u, ok := textLimit(f.Text, have.ProficiencyBonus, have.Modifiers)
			if !ok {
				continue
			}
			u.Key, u.Name, u.Source = entryKey, f.Name, f.Source
			byEntry[entryKey] = u.Key
			add(u)
		}
	}
	features("feature", have.Features)
	features("feat", have.Feats)
	for key, uses := range have.GrantedUses {
		n, short, ok := grantedUses(uses, have.ProficiencyBonus)
		if !ok {
			continue
		}
		add(LimitedUse{Key: "spell:" + slugOf(key), Name: titleOf(key), Source: have.GrantedFrom[key], Max: n,
			ShortRestRegains: short})
	}
	for i := range out {
		out[i].Used = min(int(used[out[i].Key]), out[i].Max)
	}
	return orEmpty(out), byEntry
}

// limitedKey: what use.set takes, the keys limitedUses makes.
var limitedKey = regexp.MustCompile(`^(resource:[a-z_]{1,40}|(feature|feat|spell):[a-z0-9-]{1,80})$`)

// restedUses is uses after a rest: a long one gives back every one; a short one each one's short_rest_regains (by
// key in limits; one no longer known keeps its count).
func restedUses(used map[string]int16, limits []LimitedUse, kind string) map[string]int16 {
	if kind == RestLong || len(used) == 0 {
		return nil
	}
	regains := map[string]string{}
	for _, u := range limits {
		regains[u.Key] = u.ShortRestRegains
	}
	out := map[string]int16{}
	for key, n := range used {
		switch regains[key] {
		case RegainAll:
			n = 0
		case RegainOne:
			n--
		}
		if n > 0 {
			out[key] = n
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
