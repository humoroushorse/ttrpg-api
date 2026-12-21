package tabletop

import (
	"html"
	"regexp"
	"strconv"
	"strings"
)

// What an item's text says about using it at the table (docs/vtt/lld-dnd.md, "Items at the table"): when its charges
// come back, the spells it casts and their cost, and what its last charge risks. The catalog has none of it
// structured; what doesn't read stays to the player (any amount, by hand).

// When an item's charges come back, as the clock passes it (clock.Passed kinds).
const (
	RechargeDawn     = "dawn"
	RechargeDusk     = "dusk"
	RechargeMidnight = "midnight"
)

// ItemRecharge is when an item regains its charges, and how many: Dice ("1d6 + 1"), or all of them.
type ItemRecharge struct {
	Dice string `json:"dice,omitempty"`
	All  bool   `json:"all,omitempty"`
	At   string `json:"at"`
}

// ItemCastOption is a spell an item casts, and the charges it takes: UpTo more for a higher level (0: as many as
// it has), or none.
type ItemCastOption struct {
	Name    string `json:"name"`
	Charges int    `json:"charges"`
	UpTo    *int   `json:"up_to,omitempty"`
	// the level it's cast at, when the item says ("Fireball (level 5 version)")
	Level *int `json:"level,omitempty"`
}

var (
	// "regains 1d6 + 4 expended charges daily at dawn", "regains all expended charges at dusk"
	rechargeText = regexp.MustCompile(`(?i)\bregains? (all(?: of)?(?: its| their)?(?: expended)? charges|` +
		`(\d+d\d+(?:\s*[+-]\s*\d+)?|\d+)(?: of its)?(?: expended)? charges?)[^.]{0,60}?\b(dawn|dusk|midnight|daily|each day)`)
	spaced = regexp.MustCompile(`\s*([+-])\s*`)
	// a spell's name as items write it: Burning Hands, Wall of Fire
	spellName = `([A-Z][\w'’-]*(?: (?:of |the |and |to |from |with |into |on )?[A-Z][\w'’-]*)*)`
	// "Burning Hands (1 charge), Fireball (3 charges)"
	listedCost = regexp.MustCompile(spellName + ` \((\d+) charges?\)`)
	// "expend 1 charge to cast Web", "expend 1 of its charges to cast the Web spell"
	expendCost = regexp.MustCompile(`(?i:expend) (\d+|one|two|three|four|five)(?: of its)? (?i:charges?) to cast (?:the )?` + spellName)
	// "expend 1 or more of its charges to cast the Fireball spell", "expend no more than 3 charges to cast Fireball"
	expendRange = regexp.MustCompile(`(?i:expend) (?:(\d+) or more(?: of its)?|no more than (\d+)) (?i:charges) to cast (?:the )?` + spellName)
	// a 2024 cost table's rows: <td>Burning Hands</td> <td>1</td>
	costRow   = regexp.MustCompile(`(?s)<tr>\s*<td>([^<]{1,60})</td>\s*<td>(\d+)</td>\s*</tr>`)
	costTable = regexp.MustCompile(`(?is)<table[^>]*>.*?</table>`)
	// "If you expend the wand's last charge, roll a d20. On a 1, the wand crumbles into ashes and is destroyed."
	lastCharge = regexp.MustCompile(`(?i)\blast charge\b[^.]*\.\s*(On a 1[^.]*\.)`)
	words      = map[string]int{"one": 1, "two": 2, "three": 3, "four": 4, "five": 5}
	// what a name's parentheses say: "(level 5 version)", "(save DC 18)", "(60-foot Cone)"
	nameNote  = regexp.MustCompile(`\s*\(([^)]*)\)\s*$`)
	noteLevel = regexp.MustCompile(`(?i)\blevel (\d)\b`)
)

// RechargeOf is when the item's text says its charges come back; false when it doesn't say (some never do). "Daily"
// with no time is dawn, as the books mean it.
func RechargeOf(text string) (ItemRecharge, bool) {
	m := rechargeText.FindStringSubmatch(text)
	if m == nil {
		return ItemRecharge{}, false
	}
	at := strings.ToLower(m[3])
	if at != RechargeDusk && at != RechargeMidnight {
		at = RechargeDawn
	}
	if m[2] == "" {
		return ItemRecharge{All: true, At: at}, true
	}
	return ItemRecharge{Dice: spaced.ReplaceAllString(m[2], " $1 "), At: at}, true
}

func number(s string) int {
	if n, ok := words[strings.ToLower(s)]; ok {
		return n
	}
	n, _ := strconv.Atoi(s)
	return n
}

// CastOptionsOf are the spells the item's text says it casts and their cost, from its HTML (a 2024 cost table) and
// its words, each spell once. Names are as written; the caller keeps those that are spells.
func CastOptionsOf(markup string) []ItemCastOption {
	var out []ItemCastOption
	seen := map[string]bool{}
	add := func(name string, charges int, upTo *int) {
		name = strings.TrimSpace(html.UnescapeString(name))
		var level *int
		if note := nameNote.FindStringSubmatch(name); note != nil {
			name = strings.TrimSpace(name[:len(name)-len(note[0])])
			if m := noteLevel.FindStringSubmatch(note[1]); m != nil {
				n := number(m[1])
				level = &n
			}
		}
		key := strings.ToLower(name)
		if name == "" || charges < 1 || charges > 50 || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, ItemCastOption{Name: name, Charges: charges, UpTo: upTo, Level: level})
	}
	for _, table := range costTable.FindAllString(markup, -1) {
		if !strings.Contains(strings.ToLower(table), "charge") {
			continue
		}
		for _, row := range costRow.FindAllStringSubmatch(table, -1) {
			add(row[1], number(row[2]), nil)
		}
	}
	text := PlainText(costTable.ReplaceAllString(markup, " "))
	for _, m := range listedCost.FindAllStringSubmatch(text, -1) {
		add(m[1], number(m[2]), nil)
	}
	for _, m := range expendRange.FindAllStringSubmatch(text, -1) {
		if m[2] != "" {
			upTo := number(m[2])
			add(m[3], 1, &upTo)
		} else {
			anyAmount := 0
			add(m[3], number(m[1]), &anyAmount)
		}
	}
	for _, m := range expendCost.FindAllStringSubmatch(text, -1) {
		add(m[2], number(m[1]), nil)
	}
	return out
}

// LastChargeOf is what the item's last charge risks ("On a 1, the wand crumbles into ashes and is destroyed."), when
// its text has the rule: a d20 on its last charge.
func LastChargeOf(text string) (string, bool) {
	m := lastCharge.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// usedUp is an item using takes one of: a potion, a scroll.
func usedUp(category, subcategory string) bool {
	kind := strings.ToLower(category + " " + subcategory)
	return strings.Contains(kind, "potion") || strings.Contains(kind, "scroll")
}
