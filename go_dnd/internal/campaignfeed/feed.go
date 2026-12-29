// Package campaignfeed carries a campaign's own events (not the table's) between go_dnd pods and out to the
// campaign's open streams (GET /campaigns/{id}/events, and the table's): the group inventory's, the campaign log's
// and its characters' play changing (docs/vtt/lld-dnd.md, "Group inventory", "Campaign log"). Nothing is kept here: a view reads what it shows when its
// stream opens, and again on each event.
package campaignfeed

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/bus"
)

// InventoryChanged: the stash, its coins, or a character's items changed.
const InventoryChanged = "inventory.changed"

// CharacterChanged: what CharacterIDs have in play changed (hit points, effects, slots, uses, Always on), for their
// sheets to read their card and roll situation again.
const CharacterChanged = "character.changed"

// The campaign log's events: an entry written, edited or deleted, or the log cleared (read it again).
const (
	LogAdded   = "log.added"
	LogUpdated = "log.updated"
	LogRemoved = "log.removed"
	LogCleared = "log.cleared"
)

// Who a log entry is for (campaign_log.audience).
const (
	AudienceAll     = "all"
	AudienceDMs     = "dms"
	AudienceSelf    = "self"
	AudienceSelfDMs = "self_dms"
	// a whisper: whoever wrote it and its recipients
	AudienceUsers = "users"
)

// What changed in an inventory (Event.Kind).
const (
	StashAdded   = "stash.added"
	StashUpdated = "stash.updated"
	StashRemoved = "stash.removed"
	ItemMoved    = "item.moved"
	ItemFlagged  = "item.flagged"
	CoinsMoved   = "coins.moved"
	CoinsSplit   = "coins.split"
)

// Event is one campaign event (CampaignEvent in the API).
type Event struct {
	Type       string    `json:"type"`
	CampaignID uuid.UUID `json:"campaign_id"`
	Kind       string    `json:"kind,omitempty"`
	// whose inventory or play changed, for their sheets to read it again
	CharacterIDs []uuid.UUID `json:"character_ids,omitempty"`
	// to read out: "Bryn put 5 Arrows in the stash"
	Message string    `json:"message,omitempty"`
	By      uuid.UUID `json:"by"`
	// the write's Op-Id, so the tab that made it knows it's its own
	OpID    *uuid.UUID `json:"op_id,omitempty"`
	At      time.Time  `json:"at"`
	TraceID string     `json:"trace_id,omitempty"`
	// a log event's entry (CampaignLogEntry), or the removed one's id
	Entry   json.RawMessage `json:"entry,omitempty"`
	EntryID *uuid.UUID      `json:"entry_id,omitempty"`
	// a log entry's audience, for each stream to check (Sees); streams drop it before writing the event out
	For *Audience `json:"for,omitempty"`
}

// Audience is who a log event is for: the entry's audience, whoever wrote it, and a whisper's recipients.
type Audience struct {
	Audience   string      `json:"audience"`
	AuthorID   *uuid.UUID  `json:"author_id,omitempty"`
	Recipients []uuid.UUID `json:"recipients,omitempty"`
}

// Sees is whether the member gets the event: every member gets everything but a log entry with an audience.
func (e Event) Sees(userID uuid.UUID, dm bool) bool {
	if e.For == nil {
		return true
	}
	author := e.For.AuthorID != nil && *e.For.AuthorID == userID
	switch e.For.Audience {
	case AudienceDMs:
		return dm
	case AudienceSelf:
		return author
	case AudienceSelfDMs:
		return author || dm
	case AudienceUsers:
		return author || slices.Contains(e.For.Recipients, userID)
	}
	return true
}

// subjects: dnd.campaign.{campaign_id}.inventory.changed, .log.changed and .character.changed
// (ttrpg-api/docs/nats-subjects.md).
func subjects(campaignID uuid.UUID) []string {
	return []string{fmt.Sprintf("dnd.campaign.%s.inventory.changed", campaignID),
		fmt.Sprintf("dnd.campaign.%s.log.changed", campaignID),
		fmt.Sprintf("dnd.campaign.%s.character.changed", campaignID)}
}

func subject(e Event) string {
	all := subjects(e.CampaignID)
	switch e.Type {
	case InventoryChanged:
		return all[0]
	case CharacterChanged:
		return all[2]
	}
	return all[1]
}

// buffered per stream; a stream that falls this far behind misses events until its view reads again
const listenerBuffer = 32

type campaign struct {
	subs      []bus.Subscription
	listeners map[chan Event]struct{}
}

// Feed publishes campaign events on the bus and hands what the bus delivers to this pod's open streams. A pod
// subscribes to a campaign only while it has a stream open for it.
type Feed struct {
	bus       bus.Bus
	logger    *slog.Logger
	mu        sync.Mutex
	campaigns map[uuid.UUID]*campaign
}

func New(b bus.Bus, logger *slog.Logger) *Feed {
	return &Feed{bus: b, logger: logger, campaigns: map[uuid.UUID]*campaign{}}
}

// Publish sends e to every pod, this one too. A failure is logged and dropped: the views catch up when they read
// again (opening, reconnecting, the tab coming back).
func (f *Feed) Publish(_ context.Context, e Event) {
	if f == nil {
		return
	}
	data, err := json.Marshal(e)
	if err == nil {
		err = f.bus.Publish(subject(e), data)
	}
	if err != nil {
		f.logger.Warn("campaign event not published", "campaign_id", e.CampaignID, "type", e.Type, "error", err)
	}
}

// Join starts handing the campaign's events to the returned channel; leave stops it.
func (f *Feed) Join(campaignID uuid.UUID) (events <-chan Event, leave func(), err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.campaigns[campaignID]
	if c == nil {
		c = &campaign{listeners: map[chan Event]struct{}{}}
		for _, name := range subjects(campaignID) {
			sub, err := f.bus.Subscribe(name, func(_ string, data []byte) { f.deliver(campaignID, data) })
			if err != nil {
				f.unsubscribe(campaignID, c)
				return nil, nil, err
			}
			c.subs = append(c.subs, sub)
		}
		f.campaigns[campaignID] = c
	}
	ch := make(chan Event, listenerBuffer)
	c.listeners[ch] = struct{}{}
	return ch, func() { f.leave(campaignID, ch) }, nil
}

func (f *Feed) leave(campaignID uuid.UUID, ch chan Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.campaigns[campaignID]
	if c == nil {
		return
	}
	delete(c.listeners, ch)
	if len(c.listeners) == 0 {
		f.unsubscribe(campaignID, c)
		delete(f.campaigns, campaignID)
	}
}

func (f *Feed) unsubscribe(campaignID uuid.UUID, c *campaign) {
	for _, sub := range c.subs {
		if err := sub.Unsubscribe(); err != nil {
			f.logger.Warn("campaign feed unsubscribe failed", "campaign_id", campaignID, "error", err)
		}
	}
}

func (f *Feed) deliver(campaignID uuid.UUID, data []byte) {
	var e Event
	if err := json.Unmarshal(data, &e); err != nil {
		f.logger.Warn("campaign event unreadable", "campaign_id", campaignID, "error", err)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.campaigns[campaignID]
	if c == nil {
		return
	}
	for ch := range c.listeners {
		select {
		case ch <- e:
		default:
		}
	}
}
