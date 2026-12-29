package tabletop

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// A write's events name the characters whose play changed: by their state or their active spells, each once, and
// not by what changed on the map.
func TestChangedCharacters(t *testing.T) {
	campaign, cleric, rogue := uuid.New(), uuid.New(), uuid.New()
	event := func(typ string, payload any) Event {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return Event{CampaignID: campaign, Type: typ, Payload: raw}
	}
	events := []Event{
		event(CharacterUpdated, characterUpdatedPayload{CharacterID: cleric}),
		event(SpellStarted, activeSpellPayload{Spell: ActiveSpellRecord{CharacterID: cleric}}),
		event(SpellEnded, activeSpellEndedPayload{CharacterID: rogue}),
		event(TokenMoved, map[string]any{"character_id": uuid.New()}),
	}
	got := changedCharacters(events)
	if len(got) != 1 || !slices.Equal(got[campaign], []uuid.UUID{cleric, rogue}) {
		t.Errorf("changed: %v", got)
	}
}
