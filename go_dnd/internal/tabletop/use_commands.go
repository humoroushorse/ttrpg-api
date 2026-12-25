package tabletop

import (
	"maps"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/httpx"
)

// use.set and what rests give back of limited uses (docs/vtt/lld-dnd.md, "The sheet's Actions tab and limited
// uses").

// UseSet is use.set: how many of a character's limited use are used, as the pips and counters set it.
const UseSet = "use.set"

// maxUses is the most a count may say, whatever the sheet: a DM's say-so, a resource the lists don't know.
const maxUses = 100

var useCommandFields = map[string][]string{
	UseSet: {"character_id", "use_key", "used"},
}

// limitedUsesOf is the character's limited uses as its sheet has them; nil when the table can't read sheets.
func (c *command) limitedUsesOf(characterID uuid.UUID) ([]LimitedUse, error) {
	if c.spells == nil {
		return nil, nil
	}
	have, err := c.spells(c.ctx, characterID)
	if err != nil {
		return nil, err
	}
	limited, _ := limitedUses(have, nil)
	return limited, nil
}

// setUse is use.set: the count of one limited use (use_key), 0 to its max, for the DMs and whoever may edit the
// character.
func (c *command) setUse() (Event, error) {
	var id uuid.UUID
	if present, err := c.f.decode("character_id", &id, false); err != nil || !present {
		return Event{}, firstErr(err, httpx.Unprocessable("character_id: field required"))
	}
	key, used, err := c.f.useChange()
	if err != nil {
		return Event{}, err
	}
	if !c.viewer.Known[id] {
		return Event{}, httpx.Unprocessable("character_id: not a character in this campaign")
	}
	if !c.viewer.fullHealth(id) {
		return Event{}, httpx.Forbidden("only the campaign's DMs and its player can change its limited uses")
	}
	limits, err := c.limitedUsesOf(id)
	if err != nil {
		return Event{}, err
	}
	t, err := c.reload(target{characterID: &id})
	if err != nil {
		return Event{}, err
	}
	after, err := withUse(t.state, key, used, limits)
	if err != nil {
		return Event{}, err
	}
	return c.save(t, after)
}

// useChange reads use.set's use_key and used.
func (f fields) useChange() (string, int16, error) {
	var key string
	if present, err := f.decode("use_key", &key, false); err != nil || !present {
		return "", 0, firstErr(err, httpx.Unprocessable("use_key: field required"))
	}
	if !limitedKey.MatchString(key) {
		return "", 0, httpx.Unprocessable("use_key: a limited use's key (resource:<code>, feature:<slug>, feat:<slug>, spell:<slug>)")
	}
	var used int16
	if present, err := f.decode("used", &used, false); err != nil || !present {
		return "", 0, firstErr(err, httpx.Unprocessable("used: field required"))
	}
	if used < 0 || used > maxUses {
		return "", 0, httpx.Unprocessable("used must be 0 to %d", maxUses)
	}
	return key, used, nil
}

// withUse is before with one limited use's count set, checked against the character's limits (nil: its sheet
// couldn't be read, so they aren't checked).
func withUse(before PlayState, key string, used int16, limits []LimitedUse) (PlayState, error) {
	if limits != nil {
		i := -1
		for j, u := range limits {
			if u.Key == key {
				i = j
			}
		}
		if i < 0 {
			return before, httpx.Unprocessable("use_key: %s isn't one of the character's limited uses", key)
		}
		if int(used) > limits[i].Max {
			return before, httpx.Unprocessable("used: %s has %d", limits[i].Name, limits[i].Max)
		}
	}
	after := before
	after.UsesUsed = maps.Clone(before.UsesUsed)
	if after.UsesUsed == nil {
		after.UsesUsed = map[string]int16{}
	}
	if used == 0 {
		delete(after.UsesUsed, key)
	} else {
		after.UsesUsed[key] = used
	}
	if len(after.UsesUsed) == 0 {
		after.UsesUsed = nil
	}
	return after, nil
}

// restUses is a character's limited uses after a rest, and whether that changed any.
func (c *command) restUses(characterID uuid.UUID, used map[string]int16, kind string) (map[string]int16, bool, error) {
	if len(used) == 0 {
		return used, false, nil
	}
	limits, err := c.limitedUsesOf(characterID)
	if err != nil {
		return nil, false, err
	}
	after := restedUses(used, limits, kind)
	return after, !maps.Equal(after, used), nil
}
