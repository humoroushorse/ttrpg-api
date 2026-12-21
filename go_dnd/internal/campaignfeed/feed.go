// Package campaignfeed carries a campaign's own events (not the table's) between go_dnd pods and out to the
// campaign's open streams (GET /campaigns/{id}/events): the group inventory's for now (docs/vtt/lld-dnd.md, "Group
// inventory"). Nothing is kept: a view reads what it shows when its stream opens, and again on each event.
package campaignfeed

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/bus"
)

// InventoryChanged is the only event type so far: the stash, its coins, or a character's items changed.
const InventoryChanged = "inventory.changed"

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
	// whose inventory changed, for their sheets to read it again
	CharacterIDs []uuid.UUID `json:"character_ids,omitempty"`
	// to read out: "Bryn put 5 Arrows in the stash"
	Message string    `json:"message,omitempty"`
	By      uuid.UUID `json:"by"`
	// the write's Op-Id, so the tab that made it knows it's its own
	OpID    *uuid.UUID `json:"op_id,omitempty"`
	At      time.Time  `json:"at"`
	TraceID string     `json:"trace_id,omitempty"`
}

// subject: dnd.campaign.{campaign_id}.inventory.changed (ttrpg-api/docs/nats-subjects.md).
func subject(campaignID uuid.UUID) string {
	return fmt.Sprintf("dnd.campaign.%s.inventory.changed", campaignID)
}

// buffered per stream; a stream that falls this far behind misses events until its view reads again
const listenerBuffer = 32

type campaign struct {
	sub       bus.Subscription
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
		err = f.bus.Publish(subject(e.CampaignID), data)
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
		sub, err := f.bus.Subscribe(subject(campaignID), func(_ string, data []byte) { f.deliver(campaignID, data) })
		if err != nil {
			return nil, nil, err
		}
		c.sub = sub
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
		if err := c.sub.Unsubscribe(); err != nil {
			f.logger.Warn("campaign feed unsubscribe failed", "campaign_id", campaignID, "error", err)
		}
		delete(f.campaigns, campaignID)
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
