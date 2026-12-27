package tabletop

import (
	"regexp"
	"strconv"
	"strings"
)

// Limited uses (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited uses"): what a character can do only so
// often between rests. Class resources come from the class features' uses atoms (the sheet's Resources); features,
// traits and feats from their text; granted spells from their uses ("1/long rest"). How many are used is the campaign's play state (uses_used); rests give them back.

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

// resourceUses is the character's class resources (its features' uses atoms, as the sheet counts them), and the
// features each one stands for (by lowercase name).
func resourceUses(have CharacterSpells) ([]LimitedUse, map[string]string) {
	var out []LimitedUse
	byFeature := map[string]string{}
	for _, r := range have.Resources {
		key := "resource:" + r.Code
		out = append(out, LimitedUse{Key: key, Name: r.Name, Source: have.ClassName, Max: r.Max,
			ShortRestRegains: r.ShortRest, Pool: r.Pool})
		byFeature[strings.ToLower(r.Feature)] = key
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
