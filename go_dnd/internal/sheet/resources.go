package sheet

import (
	"strconv"
	"strings"
)

// What a short rest gives back of a class resource (a long rest gives back every one).
const (
	ShortRestOne  = "one"
	ShortRestAll  = "all"
	ShortRestNone = "none"
)

// resources are the class resources the character's features' uses atoms give at this level (Rage's uses, Ki).
func (c *computer) resources() {
	for _, e := range c.effects(false, "uses") {
		n := 0
		if len(e.ByLevel) > 0 {
			n = c.byLevel(e.ByLevel)
		} else {
			n, _ = c.amount(e.Effect, c.level)
		}
		if n <= 0 || e.Resource == "" {
			continue // none yet, or unlimited (2014 Rage at level 20)
		}
		short := e.ShortRest
		if short == "" {
			short = ShortRestNone
		}
		if e.ShortRestFrom != nil && c.level >= *e.ShortRestFrom {
			short = ShortRestAll
		}
		feature := featureName(e.src.label)
		name := e.Name
		if name == "" {
			name = feature
		}
		c.sheet.Resources = append(c.sheet.Resources, Resource{Code: e.Resource, Name: name, Feature: feature, Max: n,
			ShortRest: short, Pool: e.Pool})
	}
}

// byLevel is a count by the levels it changes at ({"2": 1, "6": 2}): the highest level's at or below this one.
func (c *computer) byLevel(counts map[string]int) int {
	n, at := 0, 0
	for key, count := range counts {
		level, err := strconv.Atoi(key)
		if err == nil && level <= c.level && level >= at {
			n, at = count, level
		}
	}
	return n
}

// grantedActions are what the character's features let it do (Cunning Action, Alert's Initiative Swap).
func (c *computer) grantedActions() {
	for _, e := range c.effects(false, "granted_action") {
		c.sheet.GrantedActions = append(c.sheet.GrantedActions, GrantedAction{Source: featureName(e.src.label),
			Action: e.Action, Actions: e.Actions, Text: e.Text})
	}
}

// featureName is a source label's feature: "Rogue: Cunning Action" → Cunning Action; "Feat: Alert" → Alert.
func featureName(label string) string {
	if _, feature, found := strings.Cut(label, ": "); found {
		return feature
	}
	return label
}
