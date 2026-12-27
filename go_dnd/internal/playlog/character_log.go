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

// The log a character's sheet shows (DECISIONS.md, "The sheet stands alone"): in a campaign, its campaign's (the
// same routes and rules); with none, its own (campaign_id null), the rolls made from its sheet, seen by whoever may
// see the sheet and written by its owner and editors.

// sheetRollBody is a roll's request, as POST /characters/{id}/rolls reads it.
type sheetRollBody struct {
	Kind          string     `json:"kind"`
	CharacterID   *uuid.UUID `json:"character_id"`
	Attack        string     `json:"attack"`
	Ability       string     `json:"ability"`
	Skill         string     `json:"skill"`
	Grip          string     `json:"grip"`
	DamageType    string     `json:"damage_type"`
	Mode          string     `json:"mode"`
	ParentEntryID *uuid.UUID `json:"parent_entry_id"`
	Use           []string   `json:"use"`
	Skip          []string   `json:"skip"`
	// rolled with real dice (the dice setting's players)
	Entered *Entered `json:"entered"`
}

func (b sheetRollBody) request() sheetroll.Request {
	return sheetroll.Request{Kind: b.Kind, Attack: b.Attack, Ability: b.Ability, Skill: b.Skill, Grip: b.Grip,
		DamageType: b.DamageType, Use: b.Use, Skip: b.Skip, Mode: b.Mode}
}

// characterAccess is who the caller is to a live character.
func characterAccess(ctx context.Context, q *db.Queries, id, userID uuid.UUID) (access.Character, error) {
	row, err := q.CharacterAccess(ctx, db.CharacterAccessParams{UserID: userID, CharacterID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return access.Character{}, httpx.NotFound("Character %s not found", id)
	}
	if err != nil {
		return access.Character{}, err
	}
	return access.CharacterFrom(id, userID, row.OwnerID, row.Editor, row.CampaignID, row.CampaignOwnerID,
		row.CampaignRole, row.CampaignSettings).WithPlay(row.CharacterPlay), nil
}

// characterFor is the caller's access to the character, and its campaign (nil when it has none).
func (h *LogRoutes) characterFor(r *http.Request, id uuid.UUID) (access.Character, uuid.UUID, error) {
	userID, err := h.users.CurrentUserID(r.Context())
	if err != nil {
		return access.Character{}, uuid.Nil, err
	}
	who, err := characterAccess(r.Context(), db.New(h.replica), id, userID)
	return who, userID, err
}

// ListCharacterLog is GET /characters/{entity_id}/log.
func (h *LogRoutes) ListCharacterLog(w http.ResponseWriter, r *http.Request, id api.EntityId,
	params api.ListCharacterLogParams) {
	ctx := r.Context()
	who, _, err := h.characterFor(r, id)
	if err == nil && who.CampaignID != nil {
		h.ListCampaignLog(w, r, *who.CampaignID, api.ListCampaignLogParams{Before: params.Before,
			After: params.After, Kinds: params.Kinds, Limit: params.Limit})
		return
	}
	out, err := func() (map[string]any, error) {
		if err != nil {
			return nil, err
		}
		if err := who.Require(access.ViewSheet); err != nil {
			return nil, err
		}
		kindsAsked := []string{}
		if params.Kinds != nil {
			if kindsAsked, err = parseKinds(*params.Kinds); err != nil {
				return nil, err
			}
		}
		limit := defaultPage
		if params.Limit != nil {
			if *params.Limit < 1 || *params.Limit > maxPage {
				return nil, httpx.Unprocessable("limit must be 1 to %d", maxPage)
			}
			limit = *params.Limit
		}
		rows, err := db.New(h.replica).CharacterLogPage(ctx, db.CharacterLogPageParams{CharacterID: id,
			Before: params.Before, After: params.After, Kinds: kindsAsked, PageSize: int32(limit + 1)})
		if err != nil {
			return nil, err
		}
		entries := make([]Entry, 0, min(len(rows), limit))
		for _, row := range rows[:min(len(rows), limit)] {
			entries = append(entries, entryView(row))
		}
		return map[string]any{"entries": entries, "more": len(rows) > limit}, nil
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// RollCharacter is POST /characters/{entity_id}/rolls.
func (h *LogRoutes) RollCharacter(w http.ResponseWriter, r *http.Request, id api.EntityId, params api.RollCharacterParams) {
	ctx := r.Context()
	who, userID, err := h.characterFor(r, id)
	if err == nil && who.CampaignID != nil {
		h.rollInItsCampaign(w, r, id, *who.CampaignID, params.OpId)
		return
	}
	var out Entry
	err = func() error {
		if err != nil {
			return err
		}
		body, err := ownRollBody(r, who)
		if err != nil {
			return err
		}
		if body.CharacterID != nil && *body.CharacterID != id {
			return httpx.Unprocessable("character_id: with no campaign, only the character itself")
		}
		if err := AllowEntered(body.Entered, who.Dice(), false); err != nil {
			return err
		}
		return pgx.BeginFunc(ctx, h.master, func(tx pgx.Tx) error {
			var err error
			out, err = h.rollOwn(ctx, tx, id, userID, body, params.OpId)
			return err
		})
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// rollInItsCampaign is a roll from the sheet of a character in a campaign, into the campaign's log (whose sheet: this
// character unless the body says); initiative goes to the fight waiting for it first.
func (h *LogRoutes) rollInItsCampaign(w http.ResponseWriter, r *http.Request, characterID, campaignID uuid.UUID,
	opID *uuid.UUID) {
	var body sheetRollBody
	err := decodeBody(r, &body)
	if err == nil {
		err = checkMode(&body.Mode)
	}
	if body.CharacterID == nil && body.ParentEntryID == nil {
		body.CharacterID = &characterID
	}
	var out Entry
	if err == nil {
		out, err = h.rollInCampaign(r.Context(), campaignID, body, opID)
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// ownRollBody is what a roll and a preview with no campaign share: the caller may write the character's log, and
// the body with its mode checked.
func ownRollBody(r *http.Request, who access.Character) (sheetRollBody, error) {
	var body sheetRollBody
	if err := who.Require(access.EditBuild); err != nil {
		return body, err
	}
	if err := decodeBody(r, &body); err != nil {
		return body, err
	}
	return body, checkMode(&body.Mode)
}

// buildOwn builds a roll with no campaign.
func (h *LogRoutes) buildOwn(ctx context.Context, characterID uuid.UUID, request sheetroll.Request) (sheetroll.Built, error) {
	if h.rolls == nil {
		return sheetroll.Built{}, errNoBuilder
	}
	return h.rolls(ctx, uuid.Nil, characterID, request)
}

func checkMode(mode *string) error {
	if *mode == "" {
		*mode = dice.Normal
	}
	if !slices.Contains([]string{dice.Normal, dice.Advantage, dice.Disadvantage}, *mode) {
		return httpx.Unprocessable("mode: one of normal, advantage, disadvantage")
	}
	return nil
}

// rollOwn rolls into a character's own log, as RollFromSheet does into a campaign's.
func (h *LogRoutes) rollOwn(ctx context.Context, tx pgx.Tx, characterID, userID uuid.UUID, body sheetRollBody,
	opID *uuid.UUID) (Entry, error) {
	q := db.New(tx)
	if opID != nil {
		row, err := q.CharacterLogEntryByOp(ctx, db.CharacterLogEntryByOpParams{OpID: *opID, CharacterID: characterID})
		if err == nil { // sent again: answer with what the first send wrote
			return entryView(row), nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Entry{}, err
		}
	}
	request := body.request()
	if body.ParentEntryID != nil {
		payload, err := ownAttackEntry(ctx, q, characterID, *body.ParentEntryID, request.Kind)
		if err != nil {
			return Entry{}, err
		}
		request.Attack, request.Critical = payload.Damage.Attack, payload.natural20()
	}
	built, err := h.buildOwn(ctx, characterID, request)
	if err != nil {
		return Entry{}, err
	}
	payload, err := sheetPayload(request, built, characterID, body.ParentEntryID, body.Entered, rollDie)
	if err != nil {
		return Entry{}, err
	}
	row, err := writeOwnRoll(ctx, q, characterID, userID, payload.Body(), payload, opID)
	if err != nil {
		return Entry{}, err
	}
	if body.ParentEntryID != nil {
		if _, err := q.SetCharacterLogDamageEntry(ctx, db.SetCharacterLogDamageEntryParams{DamageEntryID: row.ID,
			UserID: userID, ID: *body.ParentEntryID, CharacterID: characterID}); errors.Is(err, pgx.ErrNoRows) {
			return Entry{}, httpx.Conflict("this attack's damage is rolled already")
		} else if err != nil {
			return Entry{}, err
		}
	}
	if len(built.Spent) > 0 {
		if h.spender == nil {
			return Entry{}, errors.New("playlog: no effect spender (SetEffectSpender wasn't called)")
		}
		if err := h.spender.SpendOwnEffects(ctx, tx, characterID, built.Spent, userID); err != nil {
			return Entry{}, err
		}
	}
	return entryView(row), nil
}

// WriteOwnRoll writes a roll (the dice panel's, a save's, with no campaign) into a character's own log in tx, with
// body as its text, under the character's name and counted in its writer's rate limit. With opID, a roll sent again
// gets the first one's entry.
func WriteOwnRoll(ctx context.Context, tx db.DBTX, characterID, userID uuid.UUID, body string, payload RollPayload,
	opID *uuid.UUID) (Entry, error) {
	q := db.New(tx)
	if opID != nil {
		row, err := q.CharacterLogEntryByOp(ctx, db.CharacterLogEntryByOpParams{OpID: *opID, CharacterID: characterID})
		if err == nil {
			return entryView(row), nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Entry{}, err
		}
	}
	row, err := writeOwnRoll(ctx, q, characterID, userID, body, payload, opID)
	if err != nil {
		return Entry{}, err
	}
	return entryView(row), nil
}

// WriteOwnNote writes a note of what happened (it died, it's stable) into a character's own log in tx, under its
// name. Not rate limited: it follows a change, not a person typing.
func WriteOwnNote(ctx context.Context, tx db.DBTX, characterID, userID uuid.UUID, kind, body string,
	payload any) error {
	q := db.New(tx)
	speaker, err := q.CharacterSpeaker(ctx, characterID)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.AddCharacterLogEntry(ctx, db.AddCharacterLogEntryParams{Kind: kind, CharacterID: characterID,
		Speaker: truncate(speaker.Name, 200), Body: truncate(body, maxBody), Payload: raw, UserID: &userID})
	return err
}

// writeOwnRoll adds a roll entry to the character's own log once its writer is under the rate limit.
func writeOwnRoll(ctx context.Context, q *db.Queries, characterID, userID uuid.UUID, body string, roll RollPayload,
	opID *uuid.UUID) (db.DndPlayLog, error) {
	writes, err := q.CharacterRecentWrites(ctx, userID)
	if err != nil {
		return db.DndPlayLog{}, err
	}
	if writes >= writesPerWindow {
		return db.DndPlayLog{}, httpx.TooManyRequests("that's %d rolls in %s: wait a moment", writes, rateWindow)
	}
	speaker, err := q.CharacterSpeaker(ctx, characterID)
	if err != nil {
		return db.DndPlayLog{}, err
	}
	payload, err := json.Marshal(roll)
	if err != nil {
		return db.DndPlayLog{}, err
	}
	return q.AddCharacterLogEntry(ctx, db.AddCharacterLogEntryParams{Kind: KindRolls, CharacterID: characterID,
		Speaker: truncate(speaker.Name, 200), Body: truncate(body, maxBody),
		Payload: payload, OpID: opID, UserID: &userID})
}

// ownAttackEntry is the attack roll in the character's own log a damage roll comes from.
func ownAttackEntry(ctx context.Context, q *db.Queries, characterID, entryID uuid.UUID, kind string) (RollPayload, error) {
	if kind != sheetroll.KindDamage {
		return RollPayload{}, httpx.Unprocessable("kind: an attack's card rolls damage")
	}
	row, err := q.CharacterLogEntry(ctx, db.CharacterLogEntryParams{ID: entryID, CharacterID: characterID})
	if errors.Is(err, pgx.ErrNoRows) {
		return RollPayload{}, httpx.NotFound("Log entry %s not found", entryID)
	}
	if err != nil {
		return RollPayload{}, err
	}
	var payload RollPayload
	if err := json.Unmarshal(row.Payload, &payload); err != nil || row.Kind != KindRolls ||
		payload.Kind != sheetroll.KindAttack || payload.Damage == nil || payload.Sheet == nil {
		return RollPayload{}, httpx.Unprocessable("parent_entry_id: not an attack roll that offers damage")
	}
	if payload.DamageEntryID != nil {
		return RollPayload{}, httpx.Conflict("this attack's damage is rolled already")
	}
	return payload, nil
}

// PreviewCharacterRoll is POST /characters/{entity_id}/rolls/preview.
func (h *LogRoutes) PreviewCharacterRoll(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	who, _, err := h.characterFor(r, id)
	if err == nil && who.CampaignID != nil {
		h.previewInCampaign(w, r, *who.CampaignID)
		return
	}
	out, err := func() (RollPreview, error) {
		if err != nil {
			return RollPreview{}, err
		}
		body, err := ownRollBody(r, who)
		if err != nil {
			return RollPreview{}, err
		}
		if body.ParentEntryID != nil {
			return RollPreview{}, httpx.Unprocessable("parent_entry_id: an attack card's damage is rolled, not previewed")
		}
		request := body.request()
		built, err := h.buildOwn(ctx, id, request)
		if err != nil {
			return RollPreview{}, err
		}
		return previewOf(request.Kind, built), nil
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
