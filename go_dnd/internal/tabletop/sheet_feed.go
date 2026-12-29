package tabletop

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
)

// Sheets follow their character's play through the campaign feed (character.changed): the table's events go only to
// the table's streams.

// changedCharacters are the characters whose play a write's events changed, by campaign, each once and in order.
func changedCharacters(events []Event) map[uuid.UUID][]uuid.UUID {
	out := map[uuid.UUID][]uuid.UUID{}
	for _, e := range events {
		switch e.Type {
		case CharacterUpdated, SpellStarted, SpellUpdated, SpellEnded:
		default:
			continue
		}
		var p struct {
			CharacterID *uuid.UUID `json:"character_id"`
			Spell       *struct {
				CharacterID uuid.UUID `json:"character_id"`
			} `json:"spell"`
		}
		if json.Unmarshal(e.Payload, &p) != nil {
			continue
		}
		id := p.CharacterID
		if id == nil && p.Spell != nil {
			id = &p.Spell.CharacterID
		}
		if id != nil && !slices.Contains(out[e.CampaignID], *id) {
			out[e.CampaignID] = append(out[e.CampaignID], *id)
		}
	}
	return out
}

// tellSheets publishes character.changed for the characters a committed write changed.
func (t *Table) tellSheets(ctx context.Context, events []Event) {
	if t.feed == nil {
		return
	}
	var by uuid.UUID
	if i := slices.IndexFunc(events, func(e Event) bool { return e.ActorID != nil }); i >= 0 {
		by = *events[i].ActorID
	}
	for campaignID, ids := range changedCharacters(events) {
		t.feed.Publish(ctx, campaignfeed.Event{Type: campaignfeed.CharacterChanged, CampaignID: campaignID,
			CharacterIDs: ids, By: by, At: time.Now().UTC()})
	}
}
