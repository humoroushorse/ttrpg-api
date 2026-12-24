package campaignlog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/internal/identity"
	db "github.com/humoroushorse/go_dnd/internal/repository/campaignlog"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// a page of the log, unless the caller asks for another size (1 to maxPage)
const (
	defaultPage = 50
	maxPage     = 100
)

// LogRoutes serves /api/v1/campaigns/{id}/log.
type LogRoutes struct {
	master, replica *pgxpool.Pool
	users           *identity.Resolver
	publisher       *Publisher
	// a character's rolls from its sheet (SetSheetRolls)
	rolls BuildFunc
	// removes the effects a roll used up, as the table does (SetEffectSpender)
	spender EffectSpender
}

// EffectSpender removes effects a sheet roll used up from the character (a Bardic Inspiration die) in the roll's
// transaction, and returns what to send once it commits. The table is one; main hands it over.
type EffectSpender interface {
	SpendEffects(ctx context.Context, tx pgx.Tx, who access.Campaign, characterID uuid.UUID, ids []uuid.UUID,
		by uuid.UUID) (func(context.Context), error)
}

// SetEffectSpender hands the log the table's effect removal. Call it at startup.
func (h *LogRoutes) SetEffectSpender(s EffectSpender) { h.spender = s }

// SetSheetRolls hands the log the characters package's roll builder, which it can't import. Call it at startup.
func (h *LogRoutes) SetSheetRolls(fn BuildFunc) { h.rolls = fn }

// NewRoutes reads from replica, writes through master, and sends what it writes through publisher.
func NewRoutes(master, replica *pgxpool.Pool, users *identity.Resolver, publisher *Publisher) *LogRoutes {
	return &LogRoutes{master: master, replica: replica, users: users, publisher: publisher}
}

// require is who the caller is to the campaign, or the error when they may not take the action.
func require(ctx context.Context, q *db.Queries, campaignID, userID uuid.UUID, a access.CampaignAction) (access.Campaign, error) {
	row, err := q.CampaignAccess(ctx, db.CampaignAccessParams{UserID: userID, CampaignID: campaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return access.Campaign{}, httpx.NotFound("Campaign %s not found", campaignID)
	}
	if err != nil {
		return access.Campaign{}, err
	}
	who := access.CampaignFrom(campaignID, userID, row.OwnerID, row.Role, row.Settings)
	return who, who.Require(a)
}

// decodeBody reads a JSON object into dst, refusing fields it doesn't have.
func decodeBody(r *http.Request, dst any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return httpx.Unprocessable("the body must be a JSON object with known fields: %v", err)
	}
	return nil
}

// messageText is a message's text without the spaces around it, 1 to maxBody characters.
func messageText(body string) (string, error) {
	text := strings.TrimSpace(body)
	if text == "" {
		return "", httpx.Unprocessable("body: a message needs some text")
	}
	if utf8.RuneCountInString(text) > maxBody {
		return "", httpx.Unprocessable("body: a message holds at most %d characters", maxBody)
	}
	return text, nil
}

// write runs fn in a transaction once the caller may take the action, and commits.
func (h *LogRoutes) write(ctx context.Context, campaignID uuid.UUID, a access.CampaignAction,
	fn func(tx pgx.Tx, q *db.Queries, who access.Campaign, userID uuid.UUID) error) error {
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		return err
	}
	tx, err := h.master.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	q := db.New(tx)
	who, err := require(ctx, q, campaignID, userID, a)
	if err != nil {
		return err
	}
	if err := fn(tx, q, who, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ListCampaignLog is GET /campaigns/{entity_id}/log.
func (h *LogRoutes) ListCampaignLog(w http.ResponseWriter, r *http.Request, id api.EntityId, params api.ListCampaignLogParams) {
	ctx := r.Context()
	out, err := func() (map[string]any, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return nil, err
		}
		q := db.New(h.replica)
		who, err := require(ctx, q, id, userID, access.UseLog)
		if err != nil {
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
		rows, err := q.LogPage(ctx, db.LogPageParams{CampaignID: id, Before: params.Before, After: params.After,
			Kinds: kindsAsked, CampaignOnly: params.CampaignOnly != nil && *params.CampaignOnly, Dm: who.Role == access.DM,
			ViewerID: userID, PageSize: int32(limit + 1)})
		if err != nil {
			return nil, err
		}
		more := len(rows) > limit
		entries := make([]Entry, 0, min(len(rows), limit))
		for _, row := range rows[:min(len(rows), limit)] {
			entries = append(entries, entryView(row))
		}
		return map[string]any{"entries": entries, "more": more}, nil
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// WriteCampaignLog is POST /campaigns/{entity_id}/log: a message to everyone, or a whisper to some members.
func (h *LogRoutes) WriteCampaignLog(w http.ResponseWriter, r *http.Request, id api.EntityId, params api.WriteCampaignLogParams) {
	ctx := r.Context()
	var body struct {
		Body        string      `json:"body"`
		Recipients  []uuid.UUID `json:"recipients"`
		CharacterID *uuid.UUID  `json:"character_id"`
	}
	if err := decodeBody(r, &body); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var out Entry
	var written bool
	err := h.write(ctx, id, access.UseLog, func(tx pgx.Tx, q *db.Queries, who access.Campaign, userID uuid.UUID) error {
		if params.OpId != nil {
			row, err := q.LogEntryByOp(ctx, db.LogEntryByOpParams{OpID: *params.OpId, CampaignID: id})
			if err == nil { // sent again: answer with what the first send wrote
				out = entryView(row)
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		text, err := messageText(body.Body)
		if err != nil {
			return err
		}
		recipients, err := whisperTo(ctx, q, id, userID, body.Recipients)
		if err != nil {
			return err
		}
		if err := CheckRate(ctx, tx, id, userID); err != nil {
			return err
		}
		speaker, characterID, err := SpeakerFor(ctx, tx, id, userID, who.Role == access.DM)
		if body.CharacterID != nil && err == nil {
			characterID = body.CharacterID
			speaker, err = SpeakerAs(ctx, tx, id, userID, *body.CharacterID)
		}
		if err != nil {
			return err
		}
		audience := campaignfeed.AudienceAll
		if len(recipients) > 0 {
			audience = campaignfeed.AudienceUsers
		}
		out, err = Write(ctx, tx, Draft{CampaignID: id, Kind: KindChat, Audience: audience, Recipients: recipients,
			CharacterID: characterID, UserID: &userID, Speaker: speaker, Body: text, OpID: params.OpId})
		written = err == nil
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if written {
		h.publisher.Added(ctx, out)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// whisperTo is a whisper's recipients: members of the campaign, each once, without the sender. None asked: everyone.
func whisperTo(ctx context.Context, q *db.Queries, campaignID, userID uuid.UUID, asked []uuid.UUID) ([]uuid.UUID, error) {
	if len(asked) == 0 {
		return nil, nil
	}
	members, err := q.MemberIDs(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	out := []uuid.UUID{}
	for _, recipient := range asked {
		if recipient == userID || slices.Contains(out, recipient) {
			continue
		}
		if !slices.Contains(members, recipient) {
			return nil, httpx.Unprocessable("recipients: %s isn't in the campaign", recipient)
		}
		out = append(out, recipient)
	}
	if len(out) == 0 {
		return nil, httpx.Unprocessable("recipients: a whisper needs someone besides you")
	}
	return out, nil
}

// message is the chat entry the caller may see, or a 404 as if it weren't there.
func message(ctx context.Context, q *db.Queries, who access.Campaign, userID, entryID uuid.UUID) (Entry, error) {
	row, err := q.LogEntry(ctx, db.LogEntryParams{ID: entryID, CampaignID: who.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, httpx.NotFound("Log entry %s not found", entryID)
	}
	if err != nil {
		return Entry{}, err
	}
	e := entryView(row)
	if !e.visible(userID, who.Role == access.DM) {
		return Entry{}, httpx.NotFound("Log entry %s not found", entryID)
	}
	if e.Kind != KindChat {
		return Entry{}, httpx.Forbidden("only messages can be changed or deleted; a DM can clear the rest")
	}
	return e, nil
}

// EditCampaignLogEntry is PATCH /campaigns/{entity_id}/log/{entry_id}: the sender changes their message's text.
func (h *LogRoutes) EditCampaignLogEntry(w http.ResponseWriter, r *http.Request, id api.EntityId, entryID api.LogEntryId) {
	ctx := r.Context()
	var body struct {
		Body string `json:"body"`
	}
	if err := decodeBody(r, &body); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var out Entry
	err := h.write(ctx, id, access.UseLog, func(_ pgx.Tx, q *db.Queries, who access.Campaign, userID uuid.UUID) error {
		e, err := message(ctx, q, who, userID, entryID)
		if err != nil {
			return err
		}
		if e.UserID == nil || *e.UserID != userID {
			return httpx.Forbidden("only its sender can edit a message")
		}
		text, err := messageText(body.Body)
		if err != nil {
			return err
		}
		row, err := q.EditLogEntry(ctx, db.EditLogEntryParams{Body: text, UserID: userID, ID: entryID, CampaignID: id})
		out = entryView(row)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.publisher.Updated(ctx, out)
	httpx.WriteJSON(w, http.StatusOK, out)
}

// DeleteCampaignLogEntry is DELETE /campaigns/{entity_id}/log/{entry_id}: the sender's, or a DM's who sees it.
func (h *LogRoutes) DeleteCampaignLogEntry(w http.ResponseWriter, r *http.Request, id api.EntityId, entryID api.LogEntryId) {
	ctx := r.Context()
	var gone Entry
	err := h.write(ctx, id, access.UseLog, func(_ pgx.Tx, q *db.Queries, who access.Campaign, userID uuid.UUID) error {
		e, err := message(ctx, q, who, userID, entryID)
		if err != nil {
			return err
		}
		if (e.UserID == nil || *e.UserID != userID) && !who.Can(access.ManageLog) {
			return httpx.Forbidden("only its sender or a DM can delete a message")
		}
		if _, err := q.DeleteLogEntry(ctx, db.DeleteLogEntryParams{ID: entryID, CampaignID: id}); err != nil {
			return err
		}
		gone = e
		return nil
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	h.publisher.Removed(ctx, gone)
	w.WriteHeader(http.StatusNoContent)
}

// ClearCampaignLog is POST /campaigns/{entity_id}/log/clear: a DM deletes entries, everything or some.
func (h *LogRoutes) ClearCampaignLog(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	var body struct {
		Kinds         []string `json:"kinds"`
		CampaignOnly  bool     `json:"campaign_only"`
		OlderThanDays *int32   `json:"older_than_days"`
	}
	if err := decodeBody(r, &body); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var removed int64
	var by uuid.UUID
	err := h.write(ctx, id, access.ManageLog, func(_ pgx.Tx, q *db.Queries, _ access.Campaign, userID uuid.UUID) error {
		kindsAsked, err := parseKinds(strings.Join(body.Kinds, ","))
		if err != nil {
			return err
		}
		var days int32
		if body.OlderThanDays != nil {
			if *body.OlderThanDays < 1 {
				return httpx.Unprocessable("older_than_days must be at least 1")
			}
			days = *body.OlderThanDays
		}
		by = userID
		removed, err = q.ClearLog(ctx, db.ClearLogParams{CampaignID: id, Kinds: kindsAsked,
			CampaignOnly: body.CampaignOnly, OlderThanDays: days})
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if removed > 0 {
		h.publisher.Cleared(ctx, id, by)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]int64{"removed": removed})
}

// RollCampaignLog is POST /campaigns/{entity_id}/log/rolls: a roll from a character's sheet, built on the server
// (the sheet page's; the table sends roll.sheet). With parent_entry_id, an attack's damage from its card.
func (h *LogRoutes) RollCampaignLog(w http.ResponseWriter, r *http.Request, id api.EntityId, params api.RollCampaignLogParams) {
	ctx := r.Context()
	var body struct {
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
	}
	if err := decodeBody(r, &body); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if body.Mode == "" {
		body.Mode = dice.Normal
	}
	if !slices.Contains([]string{dice.Normal, dice.Advantage, dice.Disadvantage}, body.Mode) {
		httpx.WriteError(w, r, httpx.Unprocessable("mode: one of normal, advantage, disadvantage"))
		return
	}
	var out Entry
	var updated *Entry
	var written bool
	var sendSpent func(context.Context)
	err := h.write(ctx, id, access.UseLog, func(tx pgx.Tx, q *db.Queries, who access.Campaign, userID uuid.UUID) error {
		if params.OpId != nil {
			row, err := q.LogEntryByOp(ctx, db.LogEntryByOpParams{OpID: *params.OpId, CampaignID: id})
			if err == nil { // sent again: answer with what the first send wrote
				out = entryView(row)
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		result, err := RollFromSheet(ctx, tx, h.rolls, rollDie, SheetRoll{CampaignID: id, UserID: userID,
			DM: who.Role == access.DM, CharacterID: body.CharacterID, Mode: body.Mode,
			Request: sheetroll.Request{Kind: body.Kind, Attack: body.Attack, Ability: body.Ability,
				Skill: body.Skill, Grip: body.Grip, DamageType: body.DamageType, Use: body.Use, Skip: body.Skip},
			ParentEntryID: body.ParentEntryID, OpID: params.OpId})
		if err != nil {
			return err
		}
		out, updated, written = result.Entry, result.Updated, true
		if len(result.Spent) == 0 {
			return nil
		}
		if h.spender == nil {
			return errors.New("campaignlog: no effect spender (SetEffectSpender wasn't called)")
		}
		sendSpent, err = h.spender.SpendEffects(ctx, tx, who, result.CharacterID, result.Spent, userID)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if written {
		h.publisher.Added(ctx, out)
		if updated != nil {
			h.publisher.Updated(ctx, *updated)
		}
	}
	if sendSpent != nil {
		sendSpent(ctx)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// PreviewCampaignLogRoll is POST /campaigns/{entity_id}/log/rolls/preview: what a sheet roll would add, nothing
// rolled or written (Show modifiers instead of rolling). The same body as a roll, but not from an attack's card.
func (h *LogRoutes) PreviewCampaignLogRoll(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	var body struct {
		Kind        string     `json:"kind"`
		CharacterID *uuid.UUID `json:"character_id"`
		Attack      string     `json:"attack"`
		Ability     string     `json:"ability"`
		Skill       string     `json:"skill"`
		Grip        string     `json:"grip"`
		DamageType  string     `json:"damage_type"`
		Mode        string     `json:"mode"`
		Use         []string   `json:"use"`
		Skip        []string   `json:"skip"`
	}
	if err := decodeBody(r, &body); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if body.Mode == "" {
		body.Mode = dice.Normal
	}
	out, err := func() (RollPreview, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return RollPreview{}, err
		}
		q := db.New(h.replica)
		who, err := require(ctx, q, id, userID, access.UseLog)
		if err != nil {
			return RollPreview{}, err
		}
		return PreviewSheetRoll(ctx, h.replica, h.rolls, SheetRoll{CampaignID: id, UserID: userID,
			DM: who.Role == access.DM, CharacterID: body.CharacterID, Mode: body.Mode,
			Request: sheetroll.Request{Kind: body.Kind, Attack: body.Attack, Ability: body.Ability, Skill: body.Skill,
				Grip: body.Grip, DamageType: body.DamageType, Use: body.Use, Skip: body.Skip}})
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
