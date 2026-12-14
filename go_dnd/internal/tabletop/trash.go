package tabletop

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// The scene trash. DELETE /vtt/scenes/{id} (scenes.go) moves a scene and everything under it to the
// trash with one deleted_at; here DMs list the trash and restore from it. The daily job
// (partitions.go) hard-deletes what has been in the trash longer than TABLE_TRASH_KEEP_DAYS.

type trashList struct {
	Entities []SceneView `json:"entities"`
	// how long a trashed scene can be restored (TABLE_TRASH_KEEP_DAYS)
	KeepDays int `json:"keep_days"`
}

// ListVttTrash is GET /vtt/campaigns/{entity_id}/trash: the campaign's trashed scenes, newest first.
func (h *TableRoutes) ListVttTrash(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	out, err := func() (trashList, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return trashList{}, err
		}
		q := db.New(h.replica)
		if _, err := require(ctx, q, id, userID, access.ManageScenes); err != nil {
			return trashList{}, err
		}
		rows, err := q.TrashedScenes(ctx, id)
		if err != nil {
			return trashList{}, err
		}
		out := trashList{Entities: make([]SceneView, 0, len(rows)), KeepDays: h.cfg.TrashKeepDays}
		for _, row := range rows {
			out.Entities = append(out.Entities, sceneView(row))
		}
		return out, nil
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// trashedSceneCampaign is sceneCampaign for a scene in the trash.
func (h *TableRoutes) trashedSceneCampaign(ctx context.Context, sceneID uuid.UUID) (uuid.UUID, error) {
	s, err := db.New(h.master).TrashedScene(ctx, sceneID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, sceneNotFound(sceneID)
	}
	return s.CampaignID, err
}

// RestoreVttScene is POST /vtt/scenes/{entity_id}/restore: the scene comes back with the scenes under it
// that were trashed with it, and their tokens. If its parent is still in the trash it comes back at the
// top level.
func (h *TableRoutes) RestoreVttScene(w http.ResponseWriter, r *http.Request, sceneID api.EntityId) {
	ctx := r.Context()
	var restored db.DndVttScene
	err := func() error {
		campaignID, err := h.trashedSceneCampaign(ctx, sceneID)
		if err != nil {
			return err
		}
		return h.write(ctx, campaignID, access.ManageScenes, func(q *db.Queries, _ access.Campaign, _ db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
			ids, err := q.TrashedTogether(ctx, db.TrashedTogetherParams{CampaignID: campaignID, ID: sceneID})
			if err != nil {
				return nil, err
			}
			if len(ids) == 0 {
				return nil, sceneNotFound(sceneID) // restored or purged a moment ago
			}
			if err := q.RestoreScenes(ctx, db.RestoreScenesParams{CampaignID: campaignID, Ids: ids, By: userID}); err != nil {
				return nil, err
			}
			row, err := liveScene(ctx, q, campaignID, sceneID)
			if err != nil {
				return nil, err
			}
			if row.ParentID != nil {
				_, err := liveScene(ctx, q, campaignID, *row.ParentID)
				var nf *httpx.Error
				switch {
				case errors.As(err, &nf) && nf.Status == http.StatusNotFound:
					if row, err = q.MoveSceneToTop(ctx, db.MoveSceneToTopParams{ID: sceneID, CampaignID: campaignID, By: userID}); err != nil {
						return nil, err
					}
				case err != nil:
					return nil, err
				}
			}
			restored = row
			e, err := appendEvent(ctx, q, campaignID, userID, nil, draft{typ: SceneRestored, audience: AudienceDMs,
				sceneID: &row.ID, payload: trashPayload{SceneIDs: ids}})
			if err != nil {
				return nil, err
			}
			// the links of the scenes back, unless their other end is still in the trash
			shown, err := linksEvents(ctx, q, campaignID, userID, ids, LinkAdded)
			return append([]Event{e}, shown...), err
		})
	}()
	if err != nil {
		writeError(w, r, asSceneNotFound(err, sceneID))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sceneView(restored))
}
