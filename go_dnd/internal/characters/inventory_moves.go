package characters

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
)

// Moving an item between the campaign's characters and the stash: all of a stack or some of it. Part of a stack
// splits it; a plain stack of the same catalog item where it lands takes it in. An item with charges moves whole,
// and a whole stack given to another character is the same row, so its charges and the DMs' flags go with it.

type moveBody struct {
	ItemID   uuid.UUID `json:"item_id"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	Quantity *int32    `json:"quantity"`
}

// moving is the item being moved, whichever side it's on.
type moving struct {
	id                       uuid.UUID
	itemID                   *uuid.UUID
	name                     string
	customName, customDesc   *string
	note                     *string
	quantity                 int32
	chargesUsed              int16
	quest, holderHidden      bool
	givenBy, givenCampaignID *uuid.UUID
	charged                  bool
}

// plain: nothing sets it apart from another of the same catalog item, so it may join a stack. One with charges
// never does: each keeps its own count
func (m moving) plain() bool {
	return m.itemID != nil && m.customName == nil && m.customDesc == nil && m.note == nil && m.chargesUsed == 0 &&
		!m.quest && !m.charged
}

// MoveInventoryItem is POST /campaigns/{entity_id}/inventory/moves.
func (h *CharacterRoutes) MoveInventoryItem(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.MoveInventoryItemParams) {
	var body moveBody
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		httpx.WriteError(w, r, httpx.Unprocessable("the body must be {item_id, from, to, quantity}: %v", err))
		return
	}
	h.inventoryWrite(w, r, id, func(ctx context.Context, q *db.Queries, p party) (inventoryChange, error) {
		from, err := p.end("from", body.From)
		if err != nil {
			return inventoryChange{}, err
		}
		to, err := p.end("to", body.To)
		if err != nil {
			return inventoryChange{}, err
		}
		if from.same(to) {
			return inventoryChange{}, httpx.Unprocessable("to: somewhere other than from")
		}
		if err := p.mayGiveFrom(from); err != nil {
			return inventoryChange{}, err
		}
		m, err := movingItem(ctx, q, p, from, body.ItemID)
		if err != nil {
			return inventoryChange{}, err
		}
		n := m.quantity
		if body.Quantity != nil {
			n = *body.Quantity
		}
		switch {
		case n < 1 || n > m.quantity:
			return inventoryChange{}, httpx.Unprocessable("quantity: 1 to %d", m.quantity)
		case m.charged && n != m.quantity:
			return inventoryChange{}, httpx.Unprocessable("quantity: an item with charges moves whole")
		}
		landed, rowMoved, err := land(ctx, q, p, m, from, to, n)
		if err != nil {
			return inventoryChange{}, err
		}
		if !rowMoved {
			if err := takeFrom(ctx, q, p, m, from, n); err != nil {
				return inventoryChange{}, err
			}
		}
		return moveChange(p, m, from, to, n, landed), nil
	})
}

func movingItem(ctx context.Context, q *db.Queries, p party, from end, itemID uuid.UUID) (moving, error) {
	if from.stash {
		row, err := q.StashItem(ctx, db.StashItemParams{ID: itemID, CampaignID: p.campaignID})
		if errors.Is(err, pgx.ErrNoRows) {
			return moving{}, httpx.NotFound("Item %s isn't in the stash", itemID)
		}
		if err != nil {
			return moving{}, err
		}
		it := row.DndCampaignItem
		_, charged := textCharges(nil, row.Description)
		return moving{id: it.ID, itemID: it.ItemID, name: row.Name, customName: it.CustomName,
			customDesc: it.CustomDescription, note: it.Note, quantity: it.Quantity, chargesUsed: it.ChargesUsed,
			quest: it.Quest, holderHidden: it.HolderHidden, charged: charged}, nil
	}
	row, err := q.CarriedItem(ctx, db.CarriedItemParams{ID: itemID, CharacterID: from.character.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return moving{}, httpx.NotFound("%s doesn't carry item %s", from.character.Name, itemID)
	}
	if err != nil {
		return moving{}, err
	}
	it := row.DndCharacterItem
	if it.Pinned {
		return moving{}, httpx.Conflict("Pinned by the DM: %s is bound to %s", row.Name, from.character.Name)
	}
	if it.Quantity < 1 {
		return moving{}, httpx.Unprocessable("%s has none of %s left", from.character.Name, row.Name)
	}
	_, charged := textCharges(nil, row.Description)
	return moving{id: it.ID, itemID: it.ItemID, name: row.Name, customName: it.CustomName,
		customDesc: it.CustomDescription, note: it.Note, quantity: it.Quantity, chargesUsed: it.ChargesUsed,
		quest: it.Quest, holderHidden: it.HolderHidden, givenBy: it.GivenBy, givenCampaignID: it.GivenCampaignID,
		charged: charged}, nil
}

// land puts n of the item where it goes, and answers with the row it landed on, and whether that's the item's own
// row (a whole stack given to another character).
func land(ctx context.Context, q *db.Queries, p party, m moving, from, to end, n int32) (uuid.UUID, bool, error) {
	if to.stash {
		if m.plain() {
			target, err := q.StashMergeTarget(ctx, db.StashMergeTargetParams{CampaignID: p.campaignID, ItemID: m.itemID})
			if err == nil {
				return target, false, q.AddStashQuantity(ctx, db.AddStashQuantityParams{ID: target, Add: n, UserID: &p.userID})
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, false, err
			}
		}
		saved, err := q.InsertStashItem(ctx, db.InsertStashItemParams{CampaignID: p.campaignID, ItemID: m.itemID,
			CustomName: m.customName, CustomDescription: m.customDesc, Quantity: n, Note: m.note,
			ChargesUsed: m.chargesUsed, Quest: m.quest, HolderHidden: m.holderHidden, UserID: &p.userID})
		return saved.ID, false, err
	}
	if m.plain() {
		target, err := q.CharacterMergeTarget(ctx, db.CharacterMergeTargetParams{CharacterID: to.character.ID, ItemID: m.itemID})
		if err == nil {
			return target, false, q.AddItemQuantity(ctx, db.AddItemQuantityParams{ID: target, Add: n, UserID: &p.userID})
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, false, err
		}
	}
	if n == m.quantity && !from.stash {
		err := q.GiveItemWhole(ctx, db.GiveItemWholeParams{ID: m.id, ToCharacterID: to.character.ID, UserID: &p.userID})
		return m.id, true, err
	}
	saved, err := q.InsertItem(ctx, db.InsertItemParams{CharacterID: to.character.ID, ItemID: m.itemID,
		CustomName: m.customName, CustomDescription: m.customDesc, Quantity: n, Note: m.note, GivenBy: m.givenBy,
		GivenCampaignID: m.givenCampaignID, UserID: &p.userID})
	if err != nil {
		return uuid.Nil, false, err
	}
	if m.chargesUsed > 0 {
		if err := q.SetItemCharges(ctx, db.SetItemChargesParams{CharacterItemID: saved.ID, Used: m.chargesUsed, By: p.userID}); err != nil {
			return uuid.Nil, false, err
		}
	}
	if m.quest || m.holderHidden {
		if _, err := q.SetItemFlags(ctx, db.SetItemFlagsParams{ID: saved.ID, CharacterID: to.character.ID,
			Quest: m.quest, HolderHidden: m.holderHidden, UserID: &p.userID}); err != nil {
			return uuid.Nil, false, err
		}
	}
	return saved.ID, false, nil
}

// takeFrom takes n of the item from where it was.
func takeFrom(ctx context.Context, q *db.Queries, p party, m moving, from end, n int32) error {
	whole := n == m.quantity
	switch {
	case from.stash && whole:
		return q.DeleteStashItem(ctx, db.DeleteStashItemParams{ID: m.id, CampaignID: p.campaignID})
	case from.stash:
		return q.AddStashQuantity(ctx, db.AddStashQuantityParams{ID: m.id, Add: -n, UserID: &p.userID})
	case whole:
		return q.DeleteItem(ctx, db.DeleteItemParams{ID: m.id, CharacterID: from.character.ID})
	}
	return q.AddItemQuantity(ctx, db.AddItemQuantityParams{ID: m.id, Add: -n, UserID: &p.userID})
}

func moveChange(p party, m moving, from, to end, n int32, landed uuid.UUID) inventoryChange {
	what := counted(n, m.name)
	after := map[string]any{"item": m.name, "quantity": n, "from": label(from), "to": label(to), "landed_on": landed}
	c := inventoryChange{action: "item.move", entity: "campaign", entityID: &p.campaignID, after: after,
		kind: campaignfeed.ItemMoved}
	switch {
	case from.stash:
		c.message = fmt.Sprintf("%s took %s from the stash", to.character.Name, what)
	case to.stash:
		c.message = fmt.Sprintf("%s put %s in the stash", from.character.Name, what)
	default:
		c.message = fmt.Sprintf("%s gave %s %s", from.character.Name, to.character.Name, what)
	}
	for _, e := range []end{from, to} {
		if e.stash {
			continue
		}
		action := "item.receive"
		if e.character.ID == from.character.ID && !from.stash {
			action = "item.give"
		}
		c.touch(e.character.ID, change{action: action, entity: "character_item", entityID: &landed, after: after})
		c.characterIDs = append(c.characterIDs, e.character.ID)
	}
	// who holds it is the DMs' to tell
	if m.quest && m.holderHidden {
		c.message, c.characterIDs = "", nil
	}
	return c
}

func label(e end) string {
	if e.stash {
		return stashEnd
	}
	return e.character.ID.String()
}
