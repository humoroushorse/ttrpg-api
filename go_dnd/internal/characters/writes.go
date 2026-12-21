package characters

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// How character changes are written: one transaction, the change logged, the table told.

// write runs fn in a transaction that checks the caller may take the action, locks the character,
// checks If-Match, skips an already applied Op-Id, bumps the version, and logs the change (as the
// caller, who may not be the owner). It answers with the character.
func (h *CharacterRoutes) write(w http.ResponseWriter, r *http.Request, id uuid.UUID, a access.CharacterAction,
	fn func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error)) {
	ctx := r.Context()
	out, err := h.writeTx(ctx, r, id, a, fn)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// change is what a write logs.
type change struct {
	action   string
	entity   string
	entityID *uuid.UUID
	before   any
	after    any
	// table events the write logged, published once it commits
	table []tabletop.Event
	// a campaign event to send once it commits (a DM flagged an item)
	campaign *campaignfeed.Event
}

// previewTx carries the transaction a sheet preview runs its operations in (see preview.go).
type previewTx struct{}

// begin starts a write's transaction: a savepoint inside a preview's transaction, so the preview
// can roll every operation back; a new transaction otherwise.
func (h *CharacterRoutes) begin(ctx context.Context) (pgx.Tx, error) {
	if outer, ok := ctx.Value(previewTx{}).(pgx.Tx); ok {
		return outer.Begin(ctx)
	}
	return h.master.Begin(ctx)
}

func (h *CharacterRoutes) writeTx(ctx context.Context, r *http.Request, id uuid.UUID, a access.CharacterAction,
	fn func(ctx context.Context, q *db.Queries, userID uuid.UUID) (change, error)) (Detail, error) {
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		return Detail{}, err
	}
	opID, err := headerUUID(r, "Op-Id")
	if err != nil {
		return Detail{}, err
	}
	tx, err := h.begin(ctx)
	if err != nil {
		return Detail{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op after Commit
	q := db.New(tx)
	who, err := requireCharacter(ctx, q, id, userID, a)
	if err != nil {
		return Detail{}, err
	}
	ctx = context.WithValue(ctx, callerKey{}, who)
	ctx = context.WithValue(ctx, writeTxKey{}, tx)
	version, err := q.LockCharacter(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, notFound(id)
	}
	if err != nil {
		return Detail{}, err
	}
	if opID != nil {
		applied, err := q.OpApplied(ctx, opID)
		if err != nil {
			return Detail{}, err
		}
		if applied { // a replay: answer with the character as it is
			return h.load(ctx, q, id)
		}
	}
	if expected := r.Header.Get("If-Match"); expected != "" {
		if want, err := strconv.Atoi(strings.Trim(expected, `"`)); err != nil || int32(want) != version {
			return Detail{}, httpx.Conflict("Character %s is at version %d, not %s; reload it and try again", id, version, expected)
		}
	}
	c, err := fn(ctx, q, userID)
	if err != nil {
		return Detail{}, constraintError(err)
	}
	if c.action != "" { // an empty change is a replay of a create that already happened
		if err := q.TouchCharacter(ctx, db.TouchCharacterParams{ID: id, UserID: &userID}); err != nil {
			return Detail{}, err
		}
		if err := logChange(ctx, q, id, userID, opID, c); err != nil {
			return Detail{}, err
		}
	}
	out, err := h.load(ctx, q, id)
	if err != nil {
		return Detail{}, err
	}
	out.Viewer = viewerOf(who)
	if err := tx.Commit(ctx); err != nil {
		return Detail{}, err
	}
	// inside a preview the commit only released a savepoint, and the whole preview is rolled back
	if _, preview := ctx.Value(previewTx{}).(pgx.Tx); !preview {
		h.table.Publish(ctx, c.table)
		if c.campaign != nil {
			c.campaign.At = time.Now().UTC()
			h.feed.Publish(ctx, *c.campaign)
		}
	}
	return out, nil
}

func logChange(ctx context.Context, q *db.Queries, id, userID uuid.UUID, opID *uuid.UUID, c change) error {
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
	return q.LogChange(ctx, db.LogChangeParams{CharacterID: id, UserID: &userID, Action: c.action, Entity: entity,
		EntityID: c.entityID, Before: asJSON(c.before), After: asJSON(c.after), OpID: opID})
}

func headerUUID(r *http.Request, name string) (*uuid.UUID, error) {
	raw := r.Header.Get(name)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, httpx.Unprocessable("%s must be a uuid", name)
	}
	return &id, nil
}

func constraintError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return httpx.Conflict("%s", pgErr.Detail)
		case "23503", "23514":
			return httpx.Unprocessable("%s", pgErr.Message)
		}
	}
	return err
}
