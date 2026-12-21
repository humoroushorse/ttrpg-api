package characters

import (
	"context"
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

// The stash's own items: put a new one in (from the catalog or by name), change one, take one out for good.

var stashItemFields = []string{"item_id", "custom_name", "custom_description", "quantity", "note", "charges_used",
	"quest", "holder_hidden"}

type stashValues struct {
	customName, customDescription, note *string
	quantity                            int32
	chargesUsed                         int16
	quest, holderHidden                 bool
}

func readStashValues(f fields, cur stashValues, dm bool) (stashValues, error) {
	var err error
	if cur.customName, err = optionalText(f, "custom_name", cur.customName); err != nil {
		return cur, err
	}
	if cur.customDescription, err = optionalText(f, "custom_description", cur.customDescription); err != nil {
		return cur, err
	}
	if cur.note, err = optionalText(f, "note", cur.note); err != nil {
		return cur, err
	}
	if _, err := f.decode("quantity", &cur.quantity, false); err != nil {
		return cur, err
	}
	if cur.quantity < 1 || cur.quantity > 10000 {
		return cur, httpx.Unprocessable("quantity: 1 to 10000 (take it out to remove it)")
	}
	if _, err := f.decode("charges_used", &cur.chargesUsed, false); err != nil {
		return cur, err
	}
	for key, dst := range map[string]*bool{"quest": &cur.quest, "holder_hidden": &cur.holderHidden} {
		if _, ok := f[key]; !ok {
			continue
		}
		if !dm {
			return cur, httpx.Forbidden("only the campaign's DMs mark quest items and hide who holds them")
		}
		if _, err := f.decode(key, dst, false); err != nil {
			return cur, err
		}
	}
	return cur, nil
}

func stashItemChange(i db.DndCampaignItem) map[string]any {
	return map[string]any{"item_id": i.ItemID, "custom_name": i.CustomName, "quantity": i.Quantity, "note": i.Note,
		"charges_used": i.ChargesUsed, "quest": i.Quest, "holder_hidden": i.HolderHidden}
}

// CreateStashItem is POST /campaigns/{entity_id}/inventory/items.
func (h *CharacterRoutes) CreateStashItem(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.CreateStashItemParams) {
	f, err := readFields(r, stashItemFields...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.inventoryWrite(w, r, id, func(ctx context.Context, q *db.Queries, p party) (inventoryChange, error) {
		var itemID *uuid.UUID
		if _, err := f.decode("item_id", &itemID, true); err != nil {
			return inventoryChange{}, err
		}
		v, err := readStashValues(f, stashValues{quantity: 1}, p.dm())
		if err != nil {
			return inventoryChange{}, err
		}
		name := deref(v.customName)
		switch {
		case itemID == nil && v.customName == nil:
			return inventoryChange{}, httpx.Unprocessable("an item needs item_id (from the catalog) or custom_name")
		case itemID != nil:
			if live, err := q.CatalogItemLive(ctx, *itemID); err != nil {
				return inventoryChange{}, err
			} else if !live {
				return inventoryChange{}, httpx.Unprocessable("item_id: item %s not found", *itemID)
			}
		}
		if v.chargesUsed != 0 {
			return inventoryChange{}, httpx.Unprocessable("charges_used: a new item has used none")
		}
		saved, err := q.InsertStashItem(ctx, db.InsertStashItemParams{CampaignID: p.campaignID, ItemID: itemID,
			CustomName: v.customName, CustomDescription: v.customDescription, Quantity: v.quantity, Note: v.note,
			Quest: v.quest, HolderHidden: v.holderHidden, UserID: &p.userID})
		if err != nil {
			return inventoryChange{}, err
		}
		if name == "" {
			if row, err := q.StashItem(ctx, db.StashItemParams{ID: saved.ID, CampaignID: p.campaignID}); err == nil {
				name = row.Name
			}
		}
		return inventoryChange{action: "stash.add", entity: "campaign_item", entityID: &saved.ID,
			after: stashItemChange(saved), kind: campaignfeed.StashAdded,
			message: fmt.Sprintf("%s went in the stash", counted(saved.Quantity, name))}, nil
	})
}

// UpdateStashItem is PATCH /campaigns/{entity_id}/inventory/items/{item_id}.
func (h *CharacterRoutes) UpdateStashItem(w http.ResponseWriter, r *http.Request, id api.EntityId, itemID api.ItemId, _ api.UpdateStashItemParams) {
	f, err := readFields(r, stashItemFields[1:]...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.inventoryWrite(w, r, id, func(ctx context.Context, q *db.Queries, p party) (inventoryChange, error) {
		row, err := q.StashItem(ctx, db.StashItemParams{ID: itemID, CampaignID: p.campaignID})
		if errors.Is(err, pgx.ErrNoRows) {
			return inventoryChange{}, httpx.NotFound("Item %s isn't in the stash", itemID)
		}
		if err != nil {
			return inventoryChange{}, err
		}
		existing := row.DndCampaignItem
		v, err := readStashValues(f, stashValues{customName: existing.CustomName,
			customDescription: existing.CustomDescription, note: existing.Note, quantity: existing.Quantity,
			chargesUsed: existing.ChargesUsed, quest: existing.Quest, holderHidden: existing.HolderHidden}, p.dm())
		if err != nil {
			return inventoryChange{}, err
		}
		if existing.ItemID == nil && v.customName == nil {
			return inventoryChange{}, httpx.Unprocessable("custom_name: a custom item needs a name")
		}
		if _, ok := f["charges_used"]; ok {
			have, named := textCharges(v.customDescription, row.Description)
			switch {
			case !named && v.chargesUsed != 0:
				return inventoryChange{}, httpx.Unprocessable("charges_used: this item's text names no charges")
			case v.chargesUsed < 0 || int(v.chargesUsed) > have:
				return inventoryChange{}, httpx.Unprocessable("charges_used must be 0 to %d", have)
			}
		}
		saved, err := q.UpdateStashItem(ctx, db.UpdateStashItemParams{ID: itemID, CampaignID: p.campaignID,
			CustomName: v.customName, CustomDescription: v.customDescription, Quantity: v.quantity, Note: v.note,
			ChargesUsed: v.chargesUsed, Quest: v.quest, HolderHidden: v.holderHidden, UserID: &p.userID})
		if err != nil {
			return inventoryChange{}, err
		}
		return inventoryChange{action: "stash.update", entity: "campaign_item", entityID: &saved.ID,
			before: stashItemChange(existing), after: stashItemChange(saved), kind: campaignfeed.StashUpdated}, nil
	})
}

// DeleteStashItem is DELETE /campaigns/{entity_id}/inventory/items/{item_id}.
func (h *CharacterRoutes) DeleteStashItem(w http.ResponseWriter, r *http.Request, id api.EntityId, itemID api.ItemId, _ api.DeleteStashItemParams) {
	h.inventoryWrite(w, r, id, func(ctx context.Context, q *db.Queries, p party) (inventoryChange, error) {
		row, err := q.StashItem(ctx, db.StashItemParams{ID: itemID, CampaignID: p.campaignID})
		if errors.Is(err, pgx.ErrNoRows) {
			return inventoryChange{}, httpx.NotFound("Item %s isn't in the stash", itemID)
		}
		if err != nil {
			return inventoryChange{}, err
		}
		if err := q.DeleteStashItem(ctx, db.DeleteStashItemParams{ID: itemID, CampaignID: p.campaignID}); err != nil {
			return inventoryChange{}, err
		}
		c := inventoryChange{action: "stash.remove", entity: "campaign_item", entityID: &row.DndCampaignItem.ID,
			before: stashItemChange(row.DndCampaignItem), kind: campaignfeed.StashRemoved,
			message: fmt.Sprintf("%s was taken out of the stash", counted(row.DndCampaignItem.Quantity, row.Name))}
		return c, nil
	})
}
