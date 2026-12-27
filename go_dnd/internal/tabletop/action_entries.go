package tabletop

// The action lists both the table and the sheet show (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited
// uses"): standard actions, attacks, features, feats and items, and the character's limited uses.

// entriesOf is a character's entries besides its spells, without stars, and its limited uses with how many are used
// (used, by key; nil: none).
func entriesOf(edition int, have CharacterSpells, used map[string]int16) ([]ActionEntry, []LimitedUse) {
	limited, byEntry := limitedUses(have, used)
	out := describe(standardEntries(edition, have.GrantedActions), edition, have.ActionRules)
	out = append(out, attackEntries(have.Attacks)...)
	out = append(out, featureEntries("feature", have.Features, byEntry, have.GrantedActions)...)
	out = append(out, featureEntries("feat", have.Feats, byEntry, have.GrantedActions)...)
	out = append(out, itemEntries(have.Items, edition)...)
	return orEmpty(out), limited
}

// SheetActions is the sheet's Actions tab: the lists under the character's own rules (its class's edition), and its
// limited uses with how many are used (used: its campaign's play state; nil: none, or not the viewer's to see).
func SheetActions(have CharacterSpells, used map[string]int16) (int, []ActionEntry, []LimitedUse) {
	edition := have.Year
	if _, ok := standardActions[edition]; !ok {
		edition = 2024
	}
	actions, limited := entriesOf(edition, have, used)
	return edition, actions, limited
}

// ParseUsesUsed reads the uses_used column; nil when empty or unreadable.
func ParseUsesUsed(raw []byte) map[string]int16 {
	return parseUses(raw)
}
