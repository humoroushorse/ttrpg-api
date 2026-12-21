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

// Coins between the campaign's characters and the stash, and splitting the stash's among the characters. Coins
// aren't changed into other kinds: what doesn't share evenly stays in the stash.

// purse is the coins where they are: the stash's, or a character's.
func purse(ctx context.Context, q *db.Queries, p party, e end) (map[string]int, error) {
	if e.stash {
		raw, err := q.CampaignCurrency(ctx, p.campaignID)
		return parseCurrency(raw), err
	}
	row, err := q.GetCharacter(ctx, e.character.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound(e.character.ID)
	}
	if err != nil {
		return nil, err
	}
	return parseCurrency(row.DndCharacter.Currency), nil
}

func savePurse(ctx context.Context, q *db.Queries, p party, e end, coins map[string]int) error {
	raw, err := json.Marshal(coins)
	if err != nil {
		return err
	}
	if e.stash {
		return q.SetCampaignCurrency(ctx, db.SetCampaignCurrencyParams{ID: p.campaignID, Currency: raw, UserID: &p.userID})
	}
	return q.SetCurrency(ctx, db.SetCurrencyParams{ID: e.character.ID, Currency: raw, UserID: &p.userID})
}

// spend takes amount out of coins, or says what's short.
func spend(coins, amount map[string]int, who string) error {
	for coin, n := range amount {
		if coins[coin] < n {
			return httpx.Conflict("%s has %d %s, not %d", who, coins[coin], coin, n)
		}
	}
	for coin, n := range amount {
		coins[coin] -= n
	}
	return nil
}

func add(coins, amount map[string]int) {
	for coin, n := range amount {
		coins[coin] += n
	}
}

func endName(e end) string {
	if e.stash {
		return "The stash"
	}
	return e.character.Name
}

// MoveInventoryCoins is POST /campaigns/{entity_id}/inventory/coins.
func (h *CharacterRoutes) MoveInventoryCoins(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.MoveInventoryCoinsParams) {
	var body struct {
		From     string         `json:"from"`
		To       string         `json:"to"`
		Currency map[string]int `json:"currency"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		httpx.WriteError(w, r, httpx.Unprocessable("the body must be {from, to, currency}: %v", err))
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
		if err := readCoins("currency", body.Currency); err != nil {
			return inventoryChange{}, err
		}
		if err := p.mayGiveFrom(from); err != nil {
			return inventoryChange{}, err
		}
		fromCoins, err := purse(ctx, q, p, from)
		if err != nil {
			return inventoryChange{}, err
		}
		if err := spend(fromCoins, body.Currency, endName(from)); err != nil {
			return inventoryChange{}, err
		}
		toCoins, err := purse(ctx, q, p, to)
		if err != nil {
			return inventoryChange{}, err
		}
		add(toCoins, body.Currency)
		for _, side := range []struct {
			e     end
			coins map[string]int
		}{{from, fromCoins}, {to, toCoins}} {
			if err := savePurse(ctx, q, p, side.e, side.coins); err != nil {
				return inventoryChange{}, err
			}
		}
		what := coinsText(body.Currency)
		after := map[string]any{"currency": body.Currency, "from": label(from), "to": label(to)}
		c := inventoryChange{action: "coins.move", entity: "campaign", entityID: &p.campaignID, after: after,
			kind: campaignfeed.CoinsMoved}
		switch {
		case from.stash:
			c.message = fmt.Sprintf("%s took %s from the stash", to.character.Name, what)
		case to.stash:
			c.message = fmt.Sprintf("%s put %s in the stash", from.character.Name, what)
		default:
			c.message = fmt.Sprintf("%s gave %s %s", from.character.Name, to.character.Name, what)
		}
		for _, e := range []end{from, to} {
			if !e.stash {
				c.touch(e.character.ID, change{action: "currency.move", entity: "campaign", entityID: &p.campaignID, after: after})
				c.characterIDs = append(c.characterIDs, e.character.ID)
			}
		}
		return c, nil
	})
}

// SplitInventoryCoins is POST /campaigns/{entity_id}/inventory/split: each share to its character, the rest stays.
func (h *CharacterRoutes) SplitInventoryCoins(w http.ResponseWriter, r *http.Request, id api.EntityId, _ api.SplitInventoryCoinsParams) {
	var body struct {
		Shares []struct {
			CharacterID uuid.UUID      `json:"character_id"`
			Currency    map[string]int `json:"currency"`
		} `json:"shares"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		httpx.WriteError(w, r, httpx.Unprocessable("the body must be {shares: [{character_id, currency}]}: %v", err))
		return
	}
	if len(body.Shares) == 0 || len(body.Shares) > 50 {
		httpx.WriteError(w, r, httpx.Unprocessable("shares: 1 to 50"))
		return
	}
	h.inventoryWrite(w, r, id, func(ctx context.Context, q *db.Queries, p party) (inventoryChange, error) {
		stash := end{stash: true}
		stashCoins, err := purse(ctx, q, p, stash)
		if err != nil {
			return inventoryChange{}, err
		}
		total := map[string]int{}
		seen := map[uuid.UUID]bool{}
		c := inventoryChange{action: "coins.split", entity: "campaign", entityID: &p.campaignID, kind: campaignfeed.CoinsSplit}
		for i, share := range body.Shares {
			character, ok := p.character(share.CharacterID)
			if !ok {
				return inventoryChange{}, httpx.Unprocessable("shares[%d].character_id: not one of the campaign's characters", i)
			}
			if seen[character.ID] {
				return inventoryChange{}, httpx.Unprocessable("shares[%d]: %s has a share already", i, character.Name)
			}
			seen[character.ID] = true
			if err := readCoins(fmt.Sprintf("shares[%d].currency", i), share.Currency); err != nil {
				return inventoryChange{}, err
			}
			add(total, share.Currency)
			e := end{character: character}
			coins, err := purse(ctx, q, p, e)
			if err != nil {
				return inventoryChange{}, err
			}
			add(coins, share.Currency)
			if err := savePurse(ctx, q, p, e, coins); err != nil {
				return inventoryChange{}, err
			}
			c.touch(character.ID, change{action: "currency.split", entity: "campaign", entityID: &p.campaignID,
				after: map[string]any{"currency": share.Currency}})
			c.characterIDs = append(c.characterIDs, character.ID)
		}
		if err := spend(stashCoins, total, "The stash"); err != nil {
			return inventoryChange{}, err
		}
		if err := savePurse(ctx, q, p, stash, stashCoins); err != nil {
			return inventoryChange{}, err
		}
		c.after = map[string]any{"shares": body.Shares, "total": total}
		c.message = fmt.Sprintf("%s shared among %d characters", coinsText(total), len(body.Shares))
		return c, nil
	})
}
