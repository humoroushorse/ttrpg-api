package playlog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/playlog"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// AddToCharacterRoll is POST /characters/{entity_id}/rolls/{entry_id}/add: one of a sheet roll's offered dice
// (Bardic Inspiration), added after the roll by whoever rolled it or a DM, in the campaign's log or the character's
// own.
func (h *LogRoutes) AddToCharacterRoll(w http.ResponseWriter, r *http.Request, id api.EntityId, entryID api.LogEntryId) {
	ctx := r.Context()
	var body struct {
		Key string `json:"key"`
	}
	who, userID, err := h.characterFor(r, id)
	if err == nil {
		err = decodeBody(r, &body)
	}
	if err == nil && body.Key == "" {
		err = httpx.Unprocessable("key: field required")
	}
	var out Entry
	switch {
	case err != nil:
	case who.CampaignID != nil:
		out, err = h.addInCampaign(ctx, *who.CampaignID, id, entryID, body.Key)
	default:
		if err = who.Require(access.EditBuild); err == nil {
			err = pgx.BeginFunc(ctx, h.master, func(tx pgx.Tx) error {
				var err error
				out, err = h.addOwn(ctx, tx, id, userID, entryID, body.Key)
				return err
			})
		}
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *LogRoutes) addInCampaign(ctx context.Context, campaignID, characterID, entryID uuid.UUID, key string) (
	Entry, error) {
	var out Entry
	var send func(context.Context)
	err := h.write(ctx, campaignID, access.UseLog, func(tx pgx.Tx, q *db.Queries, who access.Campaign, userID uuid.UUID) error {
		dm := who.Role == access.DM
		row, err := q.LogEntry(ctx, db.LogEntryParams{ID: entryID, CampaignID: campaignID})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Log entry %s not found", entryID)
		} else if err != nil {
			return err
		}
		e := entryView(row)
		if !e.visible(userID, dm) {
			return httpx.NotFound("Log entry %s not found", entryID)
		}
		payload, err := addable(e, characterID, userID, dm)
		if err != nil {
			return err
		}
		if h.rolls == nil {
			return errNoBuilder
		}
		request := payload.request()
		request.DM = dm
		built, err := h.rolls(ctx, campaignID, characterID, request)
		if err != nil {
			return err
		}
		spent, err := addDie(&payload, built.Optional, key, rollDie)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		updated, err := q.SetLogEntryRoll(ctx, db.SetLogEntryRollParams{Payload: raw, Body: truncate(payload.Body(), maxBody),
			UserID: userID, ID: entryID, CampaignID: campaignID, Before: row.Payload})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.Conflict("the roll changed meanwhile: try again")
		} else if err != nil {
			return err
		}
		out = entryView(updated)
		if len(spent) == 0 {
			return nil
		}
		if h.spender == nil {
			return errors.New("playlog: no effect spender (SetEffectSpender wasn't called)")
		}
		send, err = h.spender.SpendEffects(ctx, tx, who, characterID, spent, userID)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	h.publisher.Updated(ctx, out)
	if send != nil {
		send(ctx)
	}
	return out, nil
}

// addOwn is addInCampaign in the character's own log, for its owner and editors.
func (h *LogRoutes) addOwn(ctx context.Context, tx pgx.Tx, characterID, userID, entryID uuid.UUID, key string) (
	Entry, error) {
	q := db.New(tx)
	row, err := q.CharacterLogEntry(ctx, db.CharacterLogEntryParams{ID: entryID, CharacterID: characterID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, httpx.NotFound("Log entry %s not found", entryID)
	} else if err != nil {
		return Entry{}, err
	}
	payload, err := addable(entryView(row), characterID, userID, true)
	if err != nil {
		return Entry{}, err
	}
	built, err := h.buildOwn(ctx, characterID, payload.request())
	if err != nil {
		return Entry{}, err
	}
	spent, err := addDie(&payload, built.Optional, key, rollDie)
	if err != nil {
		return Entry{}, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return Entry{}, err
	}
	updated, err := q.SetCharacterLogEntryRoll(ctx, db.SetCharacterLogEntryRollParams{Payload: raw,
		Body: truncate(payload.Body(), maxBody), UserID: userID, ID: entryID, CharacterID: characterID, Before: row.Payload})
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, httpx.Conflict("the roll changed meanwhile: try again")
	} else if err != nil {
		return Entry{}, err
	}
	if len(spent) > 0 {
		if h.spender == nil {
			return Entry{}, errors.New("playlog: no effect spender (SetEffectSpender wasn't called)")
		}
		if err := h.spender.SpendOwnEffects(ctx, tx, characterID, spent, userID); err != nil {
			return Entry{}, err
		}
	}
	return entryView(updated), nil
}

// addable is the entry's roll when it's this character's sheet roll and the caller rolled it (or anyone may: a DM,
// an editor of a character with no campaign).
func addable(e Entry, characterID, userID uuid.UUID, anyone bool) (RollPayload, error) {
	var payload RollPayload
	if err := json.Unmarshal(e.Payload, &payload); err != nil || e.Kind != KindRolls ||
		payload.Source != RollSourceSheet || payload.Sheet == nil || payload.Sheet.CharacterID != characterID {
		return RollPayload{}, httpx.Unprocessable("entry_id: not a roll from this character's sheet")
	}
	if !anyone && (e.UserID == nil || *e.UserID != userID) {
		return RollPayload{}, httpx.Forbidden("only whoever rolled it, or a DM, adds to a roll")
	}
	if payload.DamageEntryID != nil {
		return RollPayload{}, httpx.Conflict("this attack's damage is rolled already")
	}
	return payload, nil
}

// request is the roll's request again, to read what's on the character now.
func (p RollPayload) request() sheetroll.Request {
	r := sheetroll.Request{Kind: p.Kind, Critical: p.Critical}
	if s := p.Sheet; s != nil {
		r.Attack, r.Ability, r.Skill, r.Grip, r.DamageType = s.Attack, s.Ability, s.Skill, s.Grip, s.DamageType
	}
	return r
}

// addDie rolls the roll's offered die key, as the character has it now, into its terms and total. spent: the effect
// it used up.
func addDie(payload *RollPayload, now []sheetroll.Bonus, key string, die func(int) int) ([]uuid.UUID, error) {
	i := slices.IndexFunc(payload.Optional, func(b sheetroll.Bonus) bool { return b.Key == key })
	if i < 0 {
		return nil, httpx.Unprocessable("key: not a die this roll can still take")
	}
	j := slices.IndexFunc(now, func(b sheetroll.Bonus) bool { return b.Key == key })
	if j < 0 {
		return nil, httpx.Conflict("%s isn't on the character any more", payload.Optional[i].Label)
	}
	b := now[j]
	term, err := sheetroll.BonusTerm(b, payload.Kind == sheetroll.KindDamage && payload.Critical)
	if err != nil {
		return nil, err
	}
	rolled, _, err := dice.Roll(dice.Expression{term}, dice.Normal, die)
	if err != nil {
		return nil, DiceError(err)
	}
	payload.Terms = append(payload.Terms, rolled...)
	payload.Total = payload.Terms.Total()
	if payload.Kind == sheetroll.KindDamage {
		payload.Total = max(payload.Total, 0)
	}
	payload.Expression = payload.Terms.String()
	payload.Optional = slices.Delete(slices.Clone(payload.Optional), i, i+1)
	payload.Added = append(payload.Added, b.Label)
	if b.Once && b.EffectID != nil {
		return []uuid.UUID{*b.EffectID}, nil
	}
	return nil, nil
}
