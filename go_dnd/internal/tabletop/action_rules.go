package tabletop

import "strings"

// What each standard action does (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited uses"): in 2024 the
// rules glossary's first sentence, with its whole text; in 2014, which has no glossary in the catalog, a line of our
// own.

// glossaryNames: an action's code as the glossary names it
var glossaryNames = map[string]string{"use_an_object": "use an object"}

// summaries2014 say what each 2014 standard action does, in our words
var summaries2014 = map[string]string{
	"attack":        "Make one melee or ranged attack, or more with Extra Attack.",
	ActionDash:      "Gain extra movement equal to your speed for this turn.",
	ActionDisengage: "Your movement doesn't provoke opportunity attacks for the rest of the turn.",
	ActionDodge:     "Until your next turn, attacks against you have disadvantage and your Dexterity saves advantage.",
	"help":          "Give an ally advantage on a check, or on an attack against a creature within 5 feet of you.",
	"hide":          "Make a Dexterity (Stealth) check to hide.",
	"ready":         "Pick a trigger and what you'll do; when it happens, you do it with your reaction.",
	"search":        "Look for something, with a Wisdom (Perception) or Intelligence (Investigation) check.",
	"use_an_object": "Use an object that takes your action, or handle a second one this turn.",
}

// describe fills in the standard actions' descriptions and rules text. rules: the 2024 glossary's, by lowercase name.
func describe(entries []ActionEntry, edition int, rules map[string]string) []ActionEntry {
	for i, e := range entries {
		if e.Kind != "standard" {
			continue
		}
		if edition == 2014 {
			entries[i].Detail = summaries2014[e.Code]
			continue
		}
		name := glossaryNames[e.Code]
		if name == "" {
			name = strings.ReplaceAll(e.Code, "_", " ")
		}
		if html, ok := rules[name]; ok {
			entries[i].Detail, entries[i].RulesHTML = firstSentence(PlainText(html)), html
		}
	}
	return entries
}
