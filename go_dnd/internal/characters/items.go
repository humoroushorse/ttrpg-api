package characters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
)

// A character's items, and the spells it has prepared.

var itemFields = []string{"id", "item_id", "custom_name", "custom_description", "quantity", "equipped", "attuned",
	"level_received", "note", "granted_by_id"}

func optionalText(f fields, key string, current *string) (*string, error) {
	raw, ok := f[key]
	if !ok {
		return current, nil
	}
	if isNull(raw) {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, httpx.Unprocessable("%s must be a string", key)
	}
	if s = strings.TrimSpace(s); s == "" {
		return nil, nil
	}
	return &s, nil
}

type itemValues struct {
	customName, customDescription, note *string
	quantity                            int32
	equipped, attuned                   bool
	levelReceived                       *int32
}

func readItemValues(f fields, cur itemValues) (itemValues, error) {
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
	if cur.quantity < 0 {
		return cur, httpx.Unprocessable("quantity can't be negative")
	}
	if _, err := f.decode("equipped", &cur.equipped, false); err != nil {
		return cur, err
	}
	if _, err := f.decode("attuned", &cur.attuned, false); err != nil {
		return cur, err
	}
	if _, err := f.decode("level_received", &cur.levelReceived, true); err != nil {
		return cur, err
	}
	if cur.levelReceived != nil {
		if err := checkLevel("level_received", *cur.levelReceived); err != nil {
			return cur, err
		}
	}
	return cur, nil
}

func itemChange(i db.DndCharacterItem) map[string]any {
	return map[string]any{"item_id": i.ItemID, "custom_name": i.CustomName, "quantity": i.Quantity, "equipped": i.Equipped,
		"attuned": i.Attuned, "level_received": i.LevelReceived, "note": i.Note}
}

// CreateCharacterItem is POST /characters/{entity_id}/items: a catalog item (item_id) or a custom
// one (custom_name). Items aren't held to the content rules: a DM can hand out anything.
func (h *CharacterRoutes) CreateCharacterItem(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.CreateCharacterItemParams) {
	f, err := readFields(r, itemFields...)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		var clientID, itemID, grantedBy *uuid.UUID
		for key, dst := range map[string]**uuid.UUID{"id": &clientID, "item_id": &itemID, "granted_by_id": &grantedBy} {
			if _, err := f.decode(key, dst, true); err != nil {
				return change{}, err
			}
		}
		if clientID != nil {
			if _, err := q.GetItem(ctx, db.GetItemParams{ID: *clientID, CharacterID: id}); err == nil {
				return change{}, nil // already created
			}
		}
		v, err := readItemValues(f, itemValues{quantity: 1})
		if err != nil {
			return change{}, err
		}
		if itemID == nil && v.customName == nil {
			return change{}, httpx.Unprocessable("an item needs item_id (from the catalog) or custom_name")
		}
		if itemID != nil {
			if live, err := q.CatalogItemLive(ctx, *itemID); err != nil {
				return change{}, err
			} else if !live {
				return change{}, httpx.Unprocessable("item_id: item %s not found", *itemID)
			}
		}
		if grantedBy != nil {
			if _, err := q.GetChoice(ctx, db.GetChoiceParams{ID: *grantedBy, CharacterID: id}); errors.Is(err, pgx.ErrNoRows) {
				return change{}, httpx.Unprocessable("granted_by_id: choice %s not found on this character", *grantedBy)
			} else if err != nil {
				return change{}, err
			}
		}
		saved, err := q.InsertItem(ctx, db.InsertItemParams{ID: clientID, CharacterID: id, ItemID: itemID, CustomName: v.customName,
			CustomDescription: v.customDescription, Quantity: v.quantity, Equipped: v.equipped, Attuned: v.attuned,
			LevelReceived: v.levelReceived, Note: v.note, GrantedByID: grantedBy, UserID: &userID})
		if err != nil {
			return change{}, err
		}
		return change{action: "item.add", entity: "character_item", entityID: &saved.ID, after: itemChange(saved)}, nil
	})
}

// UpdateCharacterItem is PATCH /characters/{entity_id}/items/{item_id}: quantity, equipped,
// attuned, level_received, note, custom_name, custom_description, charges_used. The player's (the owner's and
// editors'), except a DM's gift's custom_name and custom_description, which are its campaign's DMs'.
func (h *CharacterRoutes) UpdateCharacterItem(w http.ResponseWriter, r *http.Request, id api.EntityId, itemID api.ItemId, _ api.UpdateCharacterItemParams) {
	f, err := readFields(r, "custom_name", "custom_description", "quantity", "equipped", "attuned", "level_received", "note",
		"charges_used", "pinned", "quest", "holder_hidden")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.write(w, r, id, access.ChangeInventory, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		existing, err := q.GetItem(ctx, db.GetItemParams{ID: itemID, CharacterID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.NotFound("Item %s not found on this character", itemID)
		}
		if err != nil {
			return change{}, err
		}
		if err := mayChangeItem(caller(ctx), existing, f); err != nil {
			return change{}, err
		}
		v, err := readItemValues(f, itemValues{customName: existing.CustomName, customDescription: existing.CustomDescription,
			note: existing.Note, quantity: existing.Quantity, equipped: existing.Equipped, attuned: existing.Attuned,
			levelReceived: existing.LevelReceived})
		if err != nil {
			return change{}, err
		}
		if existing.ItemID == nil && v.customName == nil {
			return change{}, httpx.Unprocessable("custom_name: a custom item needs a name")
		}
		saved, err := q.UpdateItem(ctx, db.UpdateItemParams{ID: itemID, CharacterID: id, CustomName: v.customName,
			CustomDescription: v.customDescription, Quantity: v.quantity, Equipped: v.equipped, Attuned: v.attuned,
			LevelReceived: v.levelReceived, Note: v.note, UserID: &userID})
		if err != nil {
			return change{}, err
		}
		after := itemChange(saved)
		flagged, err := setFlags(ctx, q, id, existing, f, userID)
		if err != nil {
			return change{}, err
		}
		if flagged != nil {
			after["pinned"], after["quest"], after["holder_hidden"] = flagged.Pinned, flagged.Quest, flagged.HolderHidden
		}
		if _, ok := f["charges_used"]; ok {
			used, err := setCharges(ctx, q, id, saved, f, userID)
			if err != nil {
				return change{}, err
			}
			after["charges_used"] = used
		}
		c := change{action: "item.update", entity: "character_item", entityID: &saved.ID, before: itemChange(existing), after: after}
		if flagged != nil && caller(ctx).CampaignID != nil {
			c.campaign = &campaignfeed.Event{Type: campaignfeed.InventoryChanged, CampaignID: *caller(ctx).CampaignID,
				Kind: campaignfeed.ItemFlagged, By: userID}
		}
		return c, nil
	})
}

// setFlags saves the DMs' flags named in f (mayChangeItem checked who), and answers with the row; nil when none.
func setFlags(ctx context.Context, q *db.Queries, characterID uuid.UUID, item db.DndCharacterItem, f fields,
	userID uuid.UUID) (*db.DndCharacterItem, error) {
	values := map[string]*bool{"pinned": &item.Pinned, "quest": &item.Quest, "holder_hidden": &item.HolderHidden}
	named := false
	for key, dst := range values {
		if _, ok := f[key]; ok {
			named = true
			if _, err := f.decode(key, dst, false); err != nil {
				return nil, err
			}
		}
	}
	if !named {
		return nil, nil
	}
	saved, err := q.SetItemFlags(ctx, db.SetItemFlagsParams{ID: item.ID, CharacterID: characterID, Pinned: item.Pinned,
		Quest: item.Quest, HolderHidden: item.HolderHidden, UserID: &userID})
	return &saved, err
}

// setCharges saves an item's charges used (charges_used), up to the charges its text says it has.
func setCharges(ctx context.Context, q *db.Queries, characterID uuid.UUID, item db.DndCharacterItem, f fields,
	userID uuid.UUID) (int16, error) {
	var used int16
	if _, err := f.decode("charges_used", &used, false); err != nil {
		return 0, err
	}
	rows, err := q.ListItems(ctx, characterID)
	if err != nil {
		return 0, err
	}
	have, ok := 0, false
	for _, row := range rows {
		if row.DndCharacterItem.ID == item.ID {
			have, ok = itemCharges(row.DndCharacterItem, row.ItemDescription)
		}
	}
	switch {
	case !ok:
		return 0, httpx.Unprocessable("charges_used: this item's text names no charges")
	case used < 0 || int(used) > have:
		return 0, httpx.Unprocessable("charges_used must be 0 to %d", have)
	}
	return used, q.SetItemCharges(ctx, db.SetItemChargesParams{CharacterItemID: item.ID, Used: used, By: userID})
}

// DeleteCharacterItem is DELETE /characters/{entity_id}/items/{item_id}: the player drops an item
// (gifts too), or a DM takes back a gift from their campaign that nobody has changed since.
func (h *CharacterRoutes) DeleteCharacterItem(w http.ResponseWriter, r *http.Request, id api.EntityId, itemID api.ItemId, _ api.DeleteCharacterItemParams) {
	h.write(w, r, id, access.ChangeInventory, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		existing, err := q.GetItem(ctx, db.GetItemParams{ID: itemID, CharacterID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.NotFound("Item %s not found on this character", itemID)
		}
		if err != nil {
			return change{}, err
		}
		if existing.Pinned {
			return change{}, httpx.Conflict("Pinned by the DM: it's bound to this character, so it can't be dropped")
		}
		if who := caller(ctx); !who.Can(access.EditBuild) {
			switch {
			case existing.GivenBy == nil || !who.DMOf(existing.GivenCampaignID):
				return change{}, httpx.Forbidden("only the character's owner and editors can drop an item; a DM takes back only their campaign's gifts")
			case !existing.UpdatedAt.Time.Equal(existing.CreatedAt.Time):
				return change{}, httpx.Conflict("the player has changed this gift since it was given; ask them to drop it")
			}
		}
		if err := q.DeleteItem(ctx, db.DeleteItemParams{ID: itemID, CharacterID: id}); err != nil {
			return change{}, err
		}
		return change{action: "item.remove", entity: "character_item", entityID: &existing.ID, before: itemChange(existing)}, nil
	})
}

// PrepareCharacterSpell is PUT /characters/{entity_id}/prepared-spells/{spell_id}: a spell on the
// class's list, within the content rules. Going over the class's limit is allowed (the sheet warns).
func (h *CharacterRoutes) PrepareCharacterSpell(w http.ResponseWriter, r *http.Request, id api.EntityId, spellID api.SpellId, _ api.PrepareCharacterSpellParams) {
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		st, err := loadState(ctx, q, id)
		if err != nil {
			return change{}, err
		}
		class, err := q.CharacterClass(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.Unprocessable("plan level 1 (the class) before preparing spells")
		}
		if err != nil {
			return change{}, err
		}
		if err := checkEntry(ctx, q, st, "spell", spellID, false); err != nil {
			return change{}, err
		}
		prep, err := q.ClassSpellPreparation(ctx, db.ClassSpellPreparationParams{ClassID: class.ID, SpellID: spellID})
		if err != nil {
			return change{}, err
		}
		if prep.SpellLevel == 0 {
			return change{}, httpx.Unprocessable("spell_id: cantrips are picked at each class level (the class's cantrip choice points), not prepared")
		}
		if prep.Change == "level_up" {
			return change{}, httpx.Unprocessable("%s learns its spells at each level instead of preparing them: pick them at their levels", class.Name)
		}
		onList, err := q.SpellOnClassList(ctx, db.SpellOnClassListParams{SpellID: spellID, ClassID: class.ID})
		if err != nil {
			return change{}, err
		}
		if !onList {
			return change{}, httpx.Unprocessable("spell_id: that spell isn't on the %s spell list", class.Name)
		}
		if _, err := q.AddPreparedSpell(ctx, db.AddPreparedSpellParams{CharacterID: id, SpellID: spellID, ClassID: class.ID, UserID: &userID}); err != nil {
			return change{}, err
		}
		sid := uuid.UUID(spellID)
		return change{action: "spell.prepare", entity: "spell", entityID: &sid, after: map[string]any{"class_id": class.ID}}, nil
	})
}

// UnprepareCharacterSpell is DELETE /characters/{entity_id}/prepared-spells/{spell_id}.
func (h *CharacterRoutes) UnprepareCharacterSpell(w http.ResponseWriter, r *http.Request, id api.EntityId, spellID api.SpellId, _ api.UnprepareCharacterSpellParams) {
	h.write(w, r, id, access.EditBuild, func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error) {
		class, err := q.CharacterClass(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return change{}, httpx.NotFound("Spell %s isn't prepared", spellID)
		}
		if err != nil {
			return change{}, err
		}
		n, err := q.RemovePreparedSpell(ctx, db.RemovePreparedSpellParams{CharacterID: id, SpellID: spellID, ClassID: class.ID})
		if err != nil {
			return change{}, err
		}
		if n == 0 {
			return change{}, httpx.NotFound("Spell %s isn't prepared", spellID)
		}
		sid := uuid.UUID(spellID)
		return change{action: "spell.unprepare", entity: "spell", entityID: &sid, before: map[string]any{"class_id": class.ID}}, nil
	})
}
