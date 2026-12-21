package tabletop

import (
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Items in the action lists (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited uses"): what using an item
// the character carries takes, and its charges, read from the item's text. The catalog has neither structured.

// ActionItem is the code action.take takes for an item, by its entry's key.
const ActionItem = "item"

// CharacterItem is an item the character carries, with its text.
type CharacterItem struct {
	ID                 uuid.UUID
	Name               string
	Category           string
	Subcategory        string
	Rarity             string
	Equipped           bool
	Attuned            bool
	RequiresAttunement bool
	// its description (HTML), for what using it takes and its charges
	Text            string
	Quantity        int
	ChargesUsed     int
	RechargePending bool
	// the catalog spells its text names, by name in lower case
	Spells map[string]ItemSpell
}

// ItemSpell is a catalog spell an item casts.
type ItemSpell struct {
	ID    uuid.UUID
	Level int
}

// ItemOption is a spell the item casts, for the lists (VttItemOption): what it costs and the catalog spell.
type ItemOption struct {
	ItemCastOption
	SpellID uuid.UUID `json:"spell_id"`
	// the level it's cast at unless the item says: the spell's own
	SpellLevel int `json:"spell_level"`
}

// ActionItemInfo is an item entry's inventory row and tags (VttActionItem).
type ActionItemInfo struct {
	CharacterItemID    uuid.UUID `json:"character_item_id"`
	Category           string    `json:"category,omitempty"`
	Subcategory        string    `json:"subcategory,omitempty"`
	Rarity             string    `json:"rarity,omitempty"`
	RequiresAttunement bool      `json:"requires_attunement"`
	Attuned            bool      `json:"attuned"`
	ChargesMax         *int      `json:"charges_max,omitempty"`
	ChargesUsed        int       `json:"charges_used"`
	Quantity           int       `json:"quantity"`
	// using it takes one (a potion, a scroll), the row going with the last
	UsedUp bool `json:"used_up,omitempty"`
	// when its charges come back, and that the clock passed it with the players' roll waiting
	Recharge        *ItemRecharge `json:"recharge,omitempty"`
	RechargePending bool          `json:"recharge_pending,omitempty"`
	// the spells it casts, those the catalog has
	Options []ItemOption `json:"options,omitempty"`
	// what its last charge risks ("On a 1, the wand crumbles into ashes and is destroyed."): a d20 then
	LastCharge string `json:"last_charge,omitempty"`
}

var (
	// the catalog's card lines: "Wand, uncommon (requires attunement)", "Cost: 400 GP"
	cardLines = regexp.MustCompile(`(?s)<p class="app-card-(?:meta|properties)">.*?</p>`)
	tags      = regexp.MustCompile(`<[^>]+>`)
	spaces    = regexp.MustCompile(`\s+`)
	charges   = regexp.MustCompile(`(?i)\bhas (\d{1,3}) charges\b`)
	// a feat's opening line, which says nothing on its own
	benefits = regexp.MustCompile(`^You gain the following benefits\.\s*`)
)

// PlainText is an item's or feat's HTML as text, without the catalog's card line.
func PlainText(markup string) string {
	text := tags.ReplaceAllString(cardLines.ReplaceAllString(markup, ""), " ")
	text = strings.TrimSpace(spaces.ReplaceAllString(html.UnescapeString(text), " "))
	return benefits.ReplaceAllString(text, "")
}

// ItemCharges is how many charges an item's text says it has ("This wand has 7 charges"); false when none.
func ItemCharges(text string) (int, bool) {
	m := charges.FindStringSubmatch(text)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil && n > 0
}

// itemUses is what using an item takes: what its text names; else a potion's (an action in 2014, a Bonus Action
// in 2024), a scroll's, or casting from an item with charges (an action). False for the rest: armor, clothes,
// what works while worn or held.
func itemUses(it CharacterItem, text string, edition int) (string, bool) {
	if uses, ok := featureUses(text); ok {
		return uses, true
	}
	category := strings.ToLower(it.Category + " " + it.Subcategory)
	switch {
	case strings.Contains(category, "potion"):
		if edition == 2014 {
			return UsesAction, true
		}
		return UsesBonusAction, true
	case strings.Contains(category, "scroll"):
		return UsesAction, true
	}
	if _, ok := ItemCharges(text); ok && strings.Contains(strings.ToLower(text), "cast") {
		return UsesAction, true
	}
	return "", false
}

// itemEntries: the items carried that take something to use, an attuned one only while attuned.
func itemEntries(items []CharacterItem, edition int) []ActionEntry {
	var out []ActionEntry
	for _, it := range items {
		if it.RequiresAttunement && !it.Attuned {
			continue
		}
		text := PlainText(it.Text)
		uses, ok := itemUses(it, text, edition)
		if !ok {
			continue
		}
		info := &ActionItemInfo{CharacterItemID: it.ID, Category: it.Category, Subcategory: it.Subcategory,
			Rarity: it.Rarity, RequiresAttunement: it.RequiresAttunement, Attuned: it.Attuned, ChargesUsed: it.ChargesUsed,
			Quantity: it.Quantity, UsedUp: usedUp(it.Category, it.Subcategory), RechargePending: it.RechargePending}
		if n, ok := ItemCharges(text); ok {
			info.ChargesMax = &n
			info.ChargesUsed = min(it.ChargesUsed, n)
			if r, ok := RechargeOf(text); ok {
				info.Recharge = &r
			}
			info.LastCharge, _ = LastChargeOf(text)
			info.Options = itemOptions(it)
		}
		out = append(out, ActionEntry{Key: "item:" + it.ID.String(), Code: ActionItem, Name: it.Name, Uses: uses,
			Kind: "item", Detail: firstSentence(text), Source: titleOf(it.Category), Item: info})
	}
	return out
}

// itemOptions are the spells the item's text casts that the catalog has, at their cost.
func itemOptions(it CharacterItem) []ItemOption {
	var out []ItemOption
	for _, o := range CastOptionsOf(it.Text) {
		spell, ok := it.Spells[strings.ToLower(o.Name)]
		if !ok {
			continue
		}
		out = append(out, ItemOption{ItemCastOption: o, SpellID: spell.ID, SpellLevel: spell.Level})
	}
	return out
}
