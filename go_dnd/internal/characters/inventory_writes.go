package characters

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/campaignlog"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/middleware"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
)

// inventoryChange is what a write to the group inventory logs on the campaign, on each character it touched, and
// sends on the campaign's stream.
type inventoryChange struct {
	action   string
	entity   string
	entityID *uuid.UUID
	before   any
	after    any
	touched  []touched
	kind     string
	// to read out; empty for a quest item whose holder the DMs hide
	message string
	// whose inventory the stream names; none for a hidden quest item
	characterIDs []uuid.UUID
}

// touched is a character a write changed, and what its own log says.
type touched struct {
	id     uuid.UUID
	change change
}

func (c *inventoryChange) touch(id uuid.UUID, ch change) {
	c.touched = append(c.touched, touched{id: id, change: ch})
}

// inventoryWrite runs fn in one transaction with the campaign locked, so the stash's writes apply one at a time,
// logs it, answers with the inventory after it, and sends it on the campaign's stream once committed.
func (h *CharacterRoutes) inventoryWrite(w http.ResponseWriter, r *http.Request, campaignID uuid.UUID,
	fn func(ctx context.Context, q *db.Queries, p party) (inventoryChange, error)) {
	ctx := r.Context()
	out, err := func() (CampaignInventory, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return CampaignInventory{}, err
		}
		opID, err := headerUUID(r, "Op-Id")
		if err != nil {
			return CampaignInventory{}, err
		}
		tx, err := h.master.Begin(ctx)
		if err != nil {
			return CampaignInventory{}, err
		}
		defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
		q := db.New(tx)
		p, err := loadParty(ctx, q, campaignID, userID)
		if err != nil {
			return CampaignInventory{}, err
		}
		if _, err := q.LockCampaign(ctx, campaignID); errors.Is(err, pgx.ErrNoRows) {
			return CampaignInventory{}, httpx.NotFound("Campaign %s not found", campaignID)
		} else if err != nil {
			return CampaignInventory{}, err
		}
		if opID != nil {
			applied, err := q.CampaignOpApplied(ctx, *opID)
			if err != nil {
				return CampaignInventory{}, err
			}
			if applied { // a replay: answer with the inventory as it is
				return loadInventory(ctx, q, p)
			}
		}
		c, err := fn(ctx, q, p)
		if err != nil {
			return CampaignInventory{}, constraintError(err)
		}
		if err := logInventoryChange(ctx, q, p, opID, c); err != nil {
			return CampaignInventory{}, err
		}
		entry, logged, err := inventoryLogEntry(ctx, tx, p, c)
		if err != nil {
			return CampaignInventory{}, err
		}
		inventory, err := loadInventory(ctx, q, p)
		if err != nil {
			return CampaignInventory{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return CampaignInventory{}, err
		}
		h.feed.Publish(ctx, campaignfeed.Event{Type: campaignfeed.InventoryChanged, CampaignID: campaignID,
			Kind: c.kind, CharacterIDs: c.characterIDs, Message: c.message, By: userID, OpID: opID, At: time.Now().UTC(),
			TraceID: middleware.GetTraceIDFromContext(ctx)})
		if logged {
			campaignlog.NewPublisher(h.feed).Added(ctx, entry)
		}
		return inventory, nil
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// inventoryLogEntry is the change as a campaign log entry, to everyone; none when its message is kept from players (a
// quest item whose holder the DMs hide).
func inventoryLogEntry(ctx context.Context, tx pgx.Tx, p party, c inventoryChange) (campaignlog.Entry, bool, error) {
	if c.message == "" {
		return campaignlog.Entry{}, false, nil
	}
	speaker, characterID, err := campaignlog.SpeakerFor(ctx, tx, p.campaignID, p.userID, p.dm())
	if err != nil {
		return campaignlog.Entry{}, false, err
	}
	entry, err := campaignlog.Write(ctx, tx, campaignlog.Draft{CampaignID: p.campaignID, Kind: campaignlog.KindItems,
		CharacterID: characterID, UserID: &p.userID, Speaker: speaker, Body: c.message,
		Payload: map[string]any{"inventory": c.kind, "character_ids": c.characterIDs}})
	return entry, err == nil, err
}

func logInventoryChange(ctx context.Context, q *db.Queries, p party, opID *uuid.UUID, c inventoryChange) error {
	for _, t := range c.touched {
		if err := q.TouchCharacter(ctx, db.TouchCharacterParams{ID: t.id, UserID: &p.userID}); err != nil {
			return err
		}
		// the op id is the campaign's row's: it's unique, and one move touches two characters
		if err := logChange(ctx, q, t.id, p.userID, nil, t.change); err != nil {
			return err
		}
	}
	asJSON := func(v any) []byte {
		if v == nil {
			return nil
		}
		raw, _ := json.Marshal(v)
		return raw
	}
	var entity *string
	if c.entity != "" {
		entity = &c.entity
	}
	return q.LogCampaignChange(ctx, db.LogCampaignChangeParams{CampaignID: p.campaignID, CreatedBy: &p.userID,
		Action: c.action, Entity: entity, EntityID: c.entityID, Before: asJSON(c.before), After: asJSON(c.after),
		OpID: opID})
}

// coinsText: "10 gp, 5 sp"; "nothing" for none.
func coinsText(coins map[string]int) string {
	var parts []string
	for _, coin := range coinOrder {
		if n := coins[coin]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, coin))
		}
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, ", ")
}

// readCoins checks an amount of coins: known kinds, 0 or more each, more than none in all.
func readCoins(field string, coins map[string]int) error {
	some := false
	for coin, n := range coins {
		if !isCoin(coin) {
			return httpx.Unprocessable("%s.%s: coins are %v", field, coin, coinOrder)
		}
		if n < 0 {
			return httpx.Unprocessable("%s.%s: 0 or more", field, coin)
		}
		some = some || n > 0
	}
	if !some {
		return httpx.Unprocessable("%s: at least one coin", field)
	}
	return nil
}

func isCoin(coin string) bool { return slices.Contains(coinOrder, coin) }

// counted: "5 × Arrow"; one is just its name.
func counted(n int32, name string) string {
	if n == 1 {
		return name
	}
	return fmt.Sprintf("%d × %s", n, name)
}
