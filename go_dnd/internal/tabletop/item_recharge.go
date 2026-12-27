package tabletop

import (
	"errors"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/clock"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// rechargedItem is one item in items.recharged: what came back and how, or that its players' roll waits.
type rechargedItem struct {
	CharacterItemID uuid.UUID `json:"character_item_id"`
	Name            string    `json:"name"`
	// "1d6 + 1"; empty for all
	Dice     string `json:"dice,omitempty"`
	All      bool   `json:"all,omitempty"`
	Regained *int   `json:"regained,omitempty"`
	Rolls    []int  `json:"rolls,omitempty"`
	// the roll as the log shows it; told: the total rolled at the table (terms then unrolled)
	terms dice.Expression
	told  *int
	// the campaign's players roll their own: item.recharge with theirs, or Roll for me
	Pending     bool `json:"pending,omitempty"`
	ChargesLeft int  `json:"charges_left"`
	ChargesMax  int  `json:"charges_max"`
}

type itemsRechargedPayload struct {
	CharacterID uuid.UUID       `json:"character_id"`
	Items       []rechargedItem `json:"items"`
	UndoID      uuid.UUID       `json:"undo_id"`
}

// rollRecharge rolls a recharge's dice, or takes the total its player rolled at the table (entered, when the
// campaign's players roll their own, checked against what the dice can come to): the total (at least 0), the terms
// (unrolled when entered), and whether it was entered.
func (c *command) rollRecharge(text string) (int, dice.Expression, bool, error) {
	expression, err := dice.Parse(text)
	if err != nil {
		return 0, nil, false, err
	}
	if c.f.has("entered") {
		var entered playlog.Entered
		if _, err := c.f.decode("entered", &entered, false); err != nil {
			return 0, nil, false, err
		}
		if err := playlog.AllowEntered(&entered, c.who.Play.Dice, true); err != nil {
			return 0, nil, false, err
		}
		var told playlog.RollPayload
		if err := playlog.Enter(&told, "recharge", expression, dice.Normal, false, entered); err != nil {
			return 0, nil, false, err
		}
		return max(told.Total, 0), expression, true, nil
	}
	terms, total, err := dice.Roll(expression, dice.Normal, rollDie)
	return max(total, 0), terms, false, err
}

func rollsOf(terms dice.Expression) []int {
	var out []int
	for _, t := range terms {
		out = append(out, t.Rolls...)
	}
	return out
}

// rechargeOnClock recharges each of the campaign's items whose time the clock went past: all of them, or the dice's
// roll (the server's; with the campaign's players rolling their own, it waits for theirs). One undo for them all.
func (c *command) rechargeOnClock(passed []clock.Passed) ([]Event, error) {
	if len(passed) == 0 {
		return nil, nil
	}
	kinds := map[string]bool{}
	for _, p := range passed {
		kinds[p.Kind] = true
	}
	rows, err := c.q.ItemsToRecharge(c.ctx, c.scene.CampaignID)
	if err != nil {
		return nil, err
	}
	var changes []itemChange
	byCharacter := map[uuid.UUID][]rechargedItem{}
	var order []uuid.UUID
	for _, row := range rows {
		text := PlainText(row.Description)
		r, ok := RechargeOf(text)
		max, charged := ItemCharges(text)
		if !ok || !charged || !kinds[r.At] || row.RechargePending {
			continue
		}
		used := min(int(row.ChargesUsed), max)
		item := rechargedItem{CharacterItemID: row.ID, Name: row.Name, Dice: r.Dice, All: r.All, ChargesMax: max}
		pending := false
		switch {
		case r.All:
			back := used
			item.Regained, used = &back, 0
		case c.who.Play.Dice == access.DicePlayers:
			pending, item.Pending = true, true
		default:
			total, terms, _, err := c.rollRecharge(r.Dice)
			var mistake *dice.Error
			if errors.As(err, &mistake) {
				continue // dice the reader got wrong: left to the player, by hand
			}
			if err != nil {
				return nil, err
			}
			back := min(total, used)
			item.Regained, item.Rolls, item.terms, used = &back, rollsOf(terms), terms, used-back
		}
		item.ChargesLeft = max - used
		changes = append(changes, itemChange{id: row.ID, characterID: row.CharacterID, quantity: int(row.Quantity),
			used: used, pending: pending})
		if byCharacter[row.CharacterID] == nil {
			order = append(order, row.CharacterID)
		}
		byCharacter[row.CharacterID] = append(byCharacter[row.CharacterID], item)
	}
	if len(changes) == 0 {
		return nil, nil
	}
	undoID, err := c.changeItems(changes)
	if err != nil {
		return nil, err
	}
	events := make([]Event, 0, len(order))
	for _, characterID := range order {
		e, err := appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: ItemsRecharged,
			audience: AudienceAll, payload: itemsRechargedPayload{CharacterID: characterID,
				Items: byCharacter[characterID], UndoID: undoID}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
		if err := c.logRecharges(characterID, byCharacter[characterID]); err != nil {
			return nil, err
		}
	}
	return events, nil
}

// rechargeItem is item.recharge: a recharge waiting for its players' roll, rolled (rolled: each die as rolled at
// the table; left out, the server's). Its editors, or a DM.
func (c *command) rechargeItem() ([]Event, error) {
	var characterID, itemID uuid.UUID
	if present, err := c.f.decode("character_id", &characterID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("character_id: field required"))
	}
	if present, err := c.f.decode("character_item_id", &itemID, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("character_item_id: field required"))
	}
	if !c.viewer.DM() && !c.viewer.Editable[characterID] {
		return nil, httpx.Forbidden("recharge items of characters you play, or as a DM")
	}
	row, err := c.carriedItem(characterID, itemID)
	if err != nil {
		return nil, err
	}
	if !row.RechargePending {
		return nil, httpx.Conflict("%s has no recharge waiting", row.Name)
	}
	text := PlainText(row.Description)
	r, _ := RechargeOf(text)
	max, _ := ItemCharges(text)
	used := min(int(row.ChargesUsed), max)
	result := &ItemUseResult{CharacterItemID: row.ID, Name: row.Name, Quantity: int(row.Quantity)}
	back := used
	var terms dice.Expression
	var told *int
	if !r.All {
		total, rolled, entered, err := c.rollRecharge(r.Dice)
		terms = rolled
		if entered {
			told = &total
		}
		var mistake *dice.Error
		if errors.As(err, &mistake) {
			return nil, httpx.Unprocessable("%s's recharge doesn't read (%s): set its charges by hand", row.Name, r.Dice)
		}
		if err != nil {
			return nil, err
		}
		back, result.Rolls = min(total, used), rollsOf(rolled)
	}
	used -= back
	left := max - used
	result.Regained, result.ChargesLeft, result.ChargesMax = &back, &left, &max
	if _, err := c.q.SetItemUse(c.ctx, db.SetItemUseParams{ID: row.ID, Quantity: row.Quantity, ChargesUsed: int16(used),
		RechargePending: false, By: c.userID}); err != nil {
		return nil, err
	}
	c.itemResult = result
	if err := c.logRecharges(characterID, []rechargedItem{{CharacterItemID: row.ID, Name: row.Name, Dice: r.Dice,
		All: r.All, Regained: &back, Rolls: result.Rolls, terms: terms, told: told, ChargesLeft: left,
		ChargesMax: max}}); err != nil {
		return nil, err
	}
	return c.itemsChanged(characterID)
}
