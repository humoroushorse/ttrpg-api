package campaignlog

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/campaignlog"
)

// Settings are a member's own log settings in a campaign (CampaignLogSettings).
type Settings struct {
	RollShare string `json:"roll_share"`
}

// RollShare is who the member's rolls go to; everyone when they have no member row (an owner's is always there).
func RollShare(ctx context.Context, tx db.DBTX, campaignID, userID uuid.UUID) (string, error) {
	share, err := db.New(tx).RollShare(ctx, db.RollShareParams{CampaignID: campaignID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ShareEveryone, nil
	}
	return share, err
}

// ReadCampaignLogSettings is GET /campaigns/{entity_id}/log/settings.
func (h *LogRoutes) ReadCampaignLogSettings(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() (Settings, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return Settings{}, err
		}
		if _, err := require(ctx, db.New(h.replica), id, userID, access.UseLog); err != nil {
			return Settings{}, err
		}
		share, err := RollShare(ctx, h.replica, id, userID)
		return Settings{RollShare: share}, err
	}()
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// UpdateCampaignLogSettings is PUT /campaigns/{entity_id}/log/settings.
func (h *LogRoutes) UpdateCampaignLogSettings(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	var body Settings
	if err := decodeBody(r, &body); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	switch body.RollShare {
	case ShareEveryone, ShareDMs, ShareSelf:
	default:
		httpx.WriteError(w, r, httpx.Unprocessable("roll_share must be one of everyone, dms, self"))
		return
	}
	err := h.write(ctx, id, access.UseLog, func(_ pgx.Tx, q *db.Queries, _ access.Campaign, userID uuid.UUID) error {
		_, err := q.SetRollShare(ctx, db.SetRollShareParams{RollShare: body.RollShare, UserID: userID, CampaignID: id})
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}
