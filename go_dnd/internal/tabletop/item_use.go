package tabletop

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Items at the table (docs/vtt/lld-dnd.md, "Items at the table"): using one takes what it says (a potion drunk, a
// wand's charges), casting from one spends its charges as the cast is placed, the clock recharges them, and each
// use and recharge can be undone once, within the hour, unless the item changed since.
const (
	ItemUndo         = "item.undo"
	ItemRechargeRoll = "item.recharge"
	// an item of the character's changed at the table: for its editors and the DMs, to read it again
	ItemsChanged = "items.changed"
	// the clock recharged the character's items, or left them to its players' roll: its editors and the DMs
	ItemsRecharged = "items.recharged"
)

var itemCommandFields = map[string][]string{
	ItemUndo:         {"undo_id"},
	ItemRechargeRoll: {"character_id", "character_item_id", "entered"},
}

// ItemUseResult is what the command did to an item, for its answer (VttItemUse).
type ItemUseResult struct {
	CharacterItemID uuid.UUID `json:"character_item_id"`
	Name            string    `json:"name"`
	// how many are left: 0 is used up, and gone
	Quantity    int  `json:"quantity"`
	ChargesLeft *int `json:"charges_left,omitempty"`
	ChargesMax  *int `json:"charges_max,omitempty"`
	// its last charge's d20 and what a 1 does
	LastChargeRoll *int   `json:"last_charge_roll,omitempty"`
	LastCharge     string `json:"last_charge,omitempty"`
	// a recharge: how many came back, and each die
	Regained *int  `json:"regained,omitempty"`
	Rolls    []int `json:"rolls,omitempty"`
	// item.undo takes it, once, within the hour
	UndoID *uuid.UUID `json:"undo_id,omitempty"`
	// how many it took (one, or the charges spent), for the log
	spent int
}

// undoItem is one item of an undo: its whole row before, and when it was changed (nil: used up and deleted).
type undoItem struct {
	CharacterItemID uuid.UUID       `json:"character_item_id"`
	CharacterID     uuid.UUID       `json:"character_id"`
	Item            json.RawMessage `json:"item"`
	ChangedAt       *time.Time      `json:"changed_at"`
}

type itemsChangedPayload struct {
	CharacterID uuid.UUID `json:"character_id"`
}

// itemChange is what an item becomes; remove: the last one used up.
type itemChange struct {
	id, characterID uuid.UUID
	quantity, used  int
	pending, remove bool
}

// changeItems saves the changes and keeps how the items were, for one undo.
func (c *command) changeItems(changes []itemChange) (uuid.UUID, error) {
	undo := make([]undoItem, 0, len(changes))
	for _, ch := range changes {
		before, err := c.q.ItemSnapshot(c.ctx, ch.id)
		if err != nil {
			return uuid.Nil, err
		}
		entry := undoItem{CharacterItemID: ch.id, CharacterID: ch.characterID, Item: before}
		if ch.remove {
			if err := c.q.UseUpItem(c.ctx, ch.id); err != nil {
				return uuid.Nil, err
			}
		} else {
			at, err := c.q.SetItemUse(c.ctx, db.SetItemUseParams{ID: ch.id, Quantity: int32(ch.quantity),
				ChargesUsed: int16(ch.used), RechargePending: ch.pending, By: c.userID})
			if err != nil {
				return uuid.Nil, err
			}
			entry.ChangedAt = &at.Time
		}
		undo = append(undo, entry)
	}
	raw, err := json.Marshal(undo)
	if err != nil {
		return uuid.Nil, err
	}
	if err := c.q.ExpireItemUndos(c.ctx); err != nil {
		return uuid.Nil, err
	}
	return c.q.AddItemUndo(c.ctx, db.AddItemUndoParams{CampaignID: c.scene.CampaignID, Items: raw, By: c.userID})
}

// carriedItem is the character's item, or a 404.
func (c *command) carriedItem(characterID, itemID uuid.UUID) (db.CarriedItemRow, error) {
	row, err := c.q.CarriedItem(c.ctx, db.CarriedItemParams{ID: itemID, CharacterID: characterID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, httpx.NotFound("Item %s not found on this character", itemID)
	}
	return row, err
}

// useItem is action.take's item: a potion or a scroll used up, or charges spent (item_charges, default 1); armor and
// what works while worn spend nothing. key is the entry's, item:<character item id>.
func (c *command) useItem(characterID uuid.UUID, key string) ([]Event, error) {
	itemID, err := uuid.Parse(strings.TrimPrefix(key, ActionItem+":"))
	if err != nil || !strings.HasPrefix(key, ActionItem+":") {
		return nil, httpx.Unprocessable("entry_key: an item's key is item:<its id>")
	}
	row, err := c.carriedItem(characterID, itemID)
	if err != nil {
		return nil, err
	}
	result := &ItemUseResult{CharacterItemID: row.ID, Name: row.Name, Quantity: int(row.Quantity)}
	change := itemChange{id: row.ID, characterID: characterID, quantity: int(row.Quantity), used: int(row.ChargesUsed),
		pending: row.RechargePending}
	text := PlainText(row.Description)
	switch {
	case c.spendsCharges(text):
		if change.used, err = c.spendCharges(text, change.used, result); err != nil {
			return nil, err
		}
	case usedUp(deref(row.Category), deref(row.Subcategory)):
		if row.Quantity < 1 {
			return nil, httpx.Conflict("No %s left", row.Name)
		}
		change.quantity--
		change.remove = change.quantity == 0
		result.Quantity, result.spent = change.quantity, 1
	default:
		return nil, nil
	}
	undoID, err := c.changeItems([]itemChange{change})
	if err != nil {
		return nil, err
	}
	result.UndoID = &undoID
	c.itemResult = result
	if err := c.logItemUse(characterID, result); err != nil {
		return nil, err
	}
	return c.itemsChanged(characterID)
}

func (c *command) spendsCharges(text string) bool {
	_, ok := ItemCharges(text)
	return ok
}

// spendCharges takes item_charges (default 1) of what's left; spending the last, its text's d20
// (last_charge_roll, the player's own when the campaign's players roll theirs, else the server's).
func (c *command) spendCharges(text string, used int, result *ItemUseResult) (int, error) {
	max, _ := ItemCharges(text)
	used = min(used, max)
	n := 1
	if _, err := c.f.decode("item_charges", &n, false); err != nil {
		return 0, err
	}
	left := max - used
	switch {
	case n < 1:
		return 0, httpx.Unprocessable("item_charges: at least 1")
	case n > left:
		return 0, httpx.Conflict("%s has %d of %d charges left", result.Name, left, max)
	}
	used += n
	result.spent = n
	left, have := max-used, max
	result.ChargesLeft, result.ChargesMax = &left, &have
	if rule, ok := LastChargeOf(text); ok && left == 0 {
		roll, err := c.lastChargeRoll()
		if err != nil {
			return 0, err
		}
		result.LastChargeRoll, result.LastCharge = &roll, rule
	}
	return used, nil
}

func (c *command) lastChargeRoll() (int, error) {
	if !c.f.has("last_charge_roll") {
		return int(rollD20()), nil
	}
	var roll int
	if _, err := c.f.decode("last_charge_roll", &roll, false); err != nil {
		return 0, err
	}
	if c.who.Play.Dice != access.DicePlayers {
		return 0, httpx.Unprocessable("last_charge_roll: this campaign's dice are rolled by the app (its play settings)")
	}
	if roll < 1 || roll > 20 {
		return 0, httpx.Unprocessable("last_charge_roll: a d20, 1 to 20")
	}
	return roll, nil
}

// castFromItem is spell.cast's item_id: the cast spends the item's charges (item_charges) instead of a slot, at once:
// a cast on the map is sent as it's placed, so one called off never spent them.
func (c *command) castFromItem(casterID uuid.UUID, slot *string) error {
	if !c.f.has("item_id") {
		if c.f.has("item_charges") {
			return httpx.Unprocessable("item_charges: with item_id")
		}
		return nil
	}
	if c.f.has("slot") && *slot != SlotNone {
		return httpx.Unprocessable("slot: none, with item_id: the item's charges are spent instead")
	}
	*slot = SlotNone
	var itemID uuid.UUID
	if _, err := c.f.decode("item_id", &itemID, false); err != nil {
		return err
	}
	row, err := c.carriedItem(casterID, itemID)
	if err != nil {
		return err
	}
	text := PlainText(row.Description)
	if !c.spendsCharges(text) {
		return httpx.Unprocessable("item_id: %s has no charges to cast with", row.Name)
	}
	result := &ItemUseResult{CharacterItemID: row.ID, Name: row.Name, Quantity: int(row.Quantity)}
	used, err := c.spendCharges(text, int(row.ChargesUsed), result)
	if err != nil {
		return err
	}
	if _, err := c.q.SetItemUse(c.ctx, db.SetItemUseParams{ID: row.ID, Quantity: row.Quantity, ChargesUsed: int16(used),
		RechargePending: row.RechargePending, By: c.userID}); err != nil {
		return err
	}
	c.itemResult = result
	return nil
}

// undoItems is item.undo: the items as they were, unless one changed since. The one who did it, or a DM.
func (c *command) undoItems() ([]Event, error) {
	var undoID uuid.UUID
	if present, err := c.f.decode("undo_id", &undoID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("undo_id: field required"))
	}
	row, err := c.q.TakeItemUndo(c.ctx, db.TakeItemUndoParams{ID: undoID, CampaignID: c.scene.CampaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("Nothing to undo: it was undone already, or it's over an hour old")
	}
	if err != nil {
		return nil, err
	}
	if !c.viewer.DM() && (row.CreatedBy == nil || *row.CreatedBy != c.userID) {
		return nil, httpx.Forbidden("only who did it, or a DM, undoes it")
	}
	var items []undoItem
	if err := json.Unmarshal(row.Items, &items); err != nil {
		return nil, err
	}
	var events []Event
	seen := map[uuid.UUID]bool{}
	for _, it := range items {
		var n int64
		if it.ChangedAt == nil {
			n, err = c.q.ReinsertItem(c.ctx, db.ReinsertItemParams{Item: it.Item, By: c.userID})
		} else {
			n, err = c.q.RestoreItemUse(c.ctx, db.RestoreItemUseParams{ID: it.CharacterItemID, Item: it.Item,
				ChangedAt: pgTime(*it.ChangedAt), By: c.userID})
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, httpx.Conflict("It changed since; change it by hand")
		}
		if !seen[it.CharacterID] {
			seen[it.CharacterID] = true
			if err := c.logItemUndo(it.CharacterID); err != nil {
				return nil, err
			}
			changed, err := c.itemsChanged(it.CharacterID)
			if err != nil {
				return nil, err
			}
			events = append(events, changed...)
		}
	}
	return events, nil
}

// itemsChanged tells the character's editors and the DMs, wherever they are, to read its items again.
func (c *command) itemsChanged(characterID uuid.UUID) ([]Event, error) {
	e, err := appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: ItemsChanged,
		audience: AudienceAll, payload: itemsChangedPayload{CharacterID: characterID}})
	return []Event{e}, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
