package access

import (
	"encoding/json"
	"slices"

	"github.com/humoroushorse/go_dnd/internal/clock"
)

// Who rolls the game's dice (initiative, recharges, the sheet's rolls). The dice panel always rolls on the server,
// whatever this says. A character with no campaign has its own (character.play).
const (
	DiceApp     = "app"
	DicePlayers = "players"
)

// Play is a campaign's play settings: campaign.settings.play.
type Play struct {
	// app: the server rolls; players: they may enter what they rolled at the table instead (on a character's own:
	// "I roll real dice")
	Dice string `json:"dice"`
	// sorted by start; the campaign's names and roles, else Earth's hours with Twilight
	DayParts []clock.Part `json:"day_parts"`
}

// DefaultPlay: the server rolls, and the day goes by Earth's hours.
func DefaultPlay() Play { return Play{Dice: DiceApp, DayParts: clock.DefaultParts()} }

// Equal: the same settings, so a write that leaves them is no news to the table.
func (p Play) Equal(other Play) bool {
	return p.Dice == other.Dice && slices.Equal(p.DayParts, other.DayParts)
}

// ParsePlay reads settings.play from a campaign's settings document; a missing or unknown value is its default.
func ParsePlay(raw []byte) Play {
	out := DefaultPlay()
	var doc struct {
		Play *Play `json:"play"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.Play == nil {
		return out
	}
	if doc.Play.Dice == DicePlayers {
		out.Dice = DicePlayers
	}
	if parts, err := clock.Check(doc.Play.DayParts); err == nil {
		out.DayParts = parts
	}
	return out
}

// CharacterPlay reads a character's own play settings (character.play, {"dice": ...}), the same as a campaign's
// settings.play; a missing or unknown value is its default.
func CharacterPlay(raw []byte) Play {
	var play map[string]json.RawMessage
	if json.Unmarshal(raw, &play) != nil || play == nil {
		return DefaultPlay()
	}
	doc, _ := json.Marshal(map[string]any{"play": play})
	return ParsePlay(doc)
}

// Valid reports whether every value is a known one (for a write).
func (p Play) Valid() bool { return p.Dice == DiceApp || p.Dice == DicePlayers }
