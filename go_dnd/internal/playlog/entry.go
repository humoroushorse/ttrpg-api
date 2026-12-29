// Package playlog is the play log (docs/vtt/lld-dnd.md, "Campaign log"): a campaign's chat, whispers and what
// happens in play, in dnd.play_log, each entry to its audience; and a character with no campaign's own (its rolls). Other packages write entries inside their own transactions
// (Write) and send them after the commit (Publisher); the routes here read the log, send messages, edit, delete and
// clear. Entries go out on the campaign feed, and every stream checks who may see each (campaignfeed.Event.Sees).
package playlog

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/playlog"
)

// Kinds: the log's filters.
const (
	KindChat   = "chat"
	KindRolls  = "rolls"
	KindSpells = "spells"
	KindItems  = "items"
	// rests and the clock
	KindRestTime = "rest_time"
	// a fight's summary
	KindCombat = "combat"
)

var kinds = []string{KindChat, KindRolls, KindSpells, KindItems, KindRestTime, KindCombat}

// Who a member's rolls go to (campaign_member.roll_share), as the dice panel names it.
const (
	ShareEveryone = "everyone"
	// them and the DMs
	ShareDMs  = "dms"
	ShareSelf = "self"
)

// ShareAudience is the log audience a roll shared this way gets.
func ShareAudience(share string) string {
	switch share {
	case ShareDMs:
		return campaignfeed.AudienceSelfDMs
	case ShareSelf:
		return campaignfeed.AudienceSelf
	}
	return campaignfeed.AudienceAll
}

// the most a message holds, in characters (ck_play_log_body)
const maxBody = 2000

// Entry is an entry as the API returns it (CampaignLogEntry).
type Entry struct {
	ID uuid.UUID `json:"id"`
	// nil: a character's own log
	CampaignID  *uuid.UUID      `json:"campaign_id"`
	Kind        string          `json:"kind"`
	EncounterID *uuid.UUID      `json:"encounter_id"`
	Audience    string          `json:"audience"`
	Recipients  []uuid.UUID     `json:"recipients"`
	CharacterID *uuid.UUID      `json:"character_id"`
	UserID      *uuid.UUID      `json:"user_id"`
	Speaker     string          `json:"speaker"`
	Body        string          `json:"body"`
	Payload     json.RawMessage `json:"payload"`
	EditedAt    *string         `json:"edited_at"`
	CreatedAt   string          `json:"created_at"`
}

func entryView(row db.DndPlayLog) Entry {
	out := Entry{ID: row.ID, CampaignID: row.CampaignID, Kind: row.Kind, EncounterID: row.EncounterID,
		Audience: row.Audience, Recipients: row.Recipients, CharacterID: row.CharacterID, UserID: &row.CreatedBy,
		Speaker: row.Speaker, Body: row.Body, Payload: row.Payload, CreatedAt: httpx.Timestamp(row.CreatedAt.Time)}
	if out.Recipients == nil {
		out.Recipients = []uuid.UUID{}
	}
	if row.EditedAt.Valid {
		at := httpx.Timestamp(row.EditedAt.Time)
		out.EditedAt = &at
	}
	return out
}

// audience is who the entry is for, as the streams check it.
func (e Entry) audience() *campaignfeed.Audience {
	return &campaignfeed.Audience{Audience: e.Audience, AuthorID: e.UserID, Recipients: e.Recipients}
}

// visible is whether the member may see the entry: the LogPage query's rule.
func (e Entry) visible(userID uuid.UUID, dm bool) bool {
	return campaignfeed.Event{For: e.audience()}.Sees(userID, dm)
}

// parseKinds reads a comma-separated list of kinds; empty means every kind.
func parseKinds(raw string) ([]string, error) {
	out := []string{}
	for _, kind := range strings.Split(raw, ",") {
		kind = strings.TrimSpace(kind)
		if kind == "" {
			continue
		}
		if !slices.Contains(kinds, kind) {
			return nil, httpx.Unprocessable("kinds: %q isn't one of %s", kind, strings.Join(kinds, ", "))
		}
		if !slices.Contains(out, kind) {
			out = append(out, kind)
		}
	}
	return out, nil
}
