package tabletop

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A scene's start layout: the DM saves where its tokens are, and a reset puts the scene back to it. The
// layout is a copy of the token rows (dnd_vtt.scene_start_token), so a reset brings back tokens removed
// since, under their own ids. A reset is one scene.reset event, and every tab on the scene loads it
// again: one row in the log however many tokens changed, and the same event will reset walls, fog and
// drawings once scenes have them.

// SaveVttSceneStart is PUT /vtt/scenes/{entity_id}/start: the scene's tokens, as they are now, become
// its start layout, replacing the one saved before.
func (h *TableRoutes) SaveVttSceneStart(w http.ResponseWriter, r *http.Request, sceneID api.EntityId) {
	ctx := r.Context()
	var saved db.DndVttScene
	err := func() error {
		campaignID, err := h.sceneCampaign(ctx, sceneID)
		if err != nil {
			return err
		}
		return h.write(ctx, campaignID, access.ViewTable, func(q *db.Queries, who access.Campaign, st db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
			if err := requireManage(who, sceneID, st); err != nil {
				return nil, err
			}
			if _, err := liveScene(ctx, q, campaignID, sceneID); err != nil {
				return nil, err
			}
			if err := q.ClearSceneStart(ctx, db.ClearSceneStartParams{SceneID: sceneID, CampaignID: campaignID}); err != nil {
				return nil, err
			}
			n, err := q.SaveSceneStart(ctx, db.SaveSceneStartParams{SceneID: sceneID, CampaignID: campaignID, By: userID})
			if err != nil {
				return nil, err
			}
			row, err := q.MarkSceneStartSaved(ctx, db.MarkSceneStartSavedParams{ID: sceneID, CampaignID: campaignID, By: userID})
			if err != nil {
				return nil, err
			}
			saved = row
			e, err := appendEvent(ctx, q, campaignID, userID, nil, draft{typ: SceneStartSaved, audience: AudienceDMs,
				sceneID: &row.ID, payload: startSavedPayload{StartSavedAt: httpx.Timestamp(row.StartSavedAt.Time), Tokens: n}})
			return []Event{e}, err
		})
	}()
	if err != nil {
		writeError(w, r, asSceneNotFound(err, sceneID))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sceneView(saved))
}

// takeBackStartTokens removes, from wherever they are, the tokens of the scene's start layout that went to another
// scene through a link: a token.removed on each, and out of a fight there.
func takeBackStartTokens(ctx context.Context, q *db.Queries, who access.Campaign, st db.LockTableStateRow,
	s db.DndVttScene, by uuid.UUID, stats StatsFunc) ([]Event, error) {
	elsewhere, err := q.StartTokensElsewhere(ctx, db.StartTokensElsewhereParams{SceneID: s.ID, CampaignID: s.CampaignID})
	if err != nil {
		return nil, err
	}
	var events []Event
	for _, t := range elsewhere {
		// a scene in the trash too: the token's id is still taken
		there, err := q.Scene(ctx, t.SceneID)
		if err != nil {
			return nil, err
		}
		c, err := newCommand(ctx, q, who, st, there, by, nil, fields{}, stats)
		if err != nil {
			return nil, err
		}
		gone, err := c.removeToken(t)
		if err != nil {
			return nil, err
		}
		events = append(events, gone...)
	}
	return events, nil
}

// ResetVttScene is POST /vtt/scenes/{entity_id}/reset: the scene goes back to its start layout. Tokens
// placed since go, removed ones come back, every token goes back to its spot; a token of a character
// that left the campaign stays gone.
func (h *TableRoutes) ResetVttScene(w http.ResponseWriter, r *http.Request, sceneID api.EntityId) {
	ctx := r.Context()
	var out seqResult
	err := func() error {
		campaignID, err := h.sceneCampaign(ctx, sceneID)
		if err != nil {
			return err
		}
		return h.write(ctx, campaignID, access.ViewTable, func(q *db.Queries, who access.Campaign, st db.LockTableStateRow, userID uuid.UUID) ([]Event, error) {
			if err := requireManage(who, sceneID, st); err != nil {
				return nil, err
			}
			s, err := liveScene(ctx, q, campaignID, sceneID)
			if err != nil {
				return nil, err
			}
			if !s.StartSavedAt.Valid {
				return nil, httpx.Conflict("this scene has no start saved yet; save one first")
			}
			// the fight ends first: its tokens are about to be replaced
			ended, err := endFights(ctx, q, who, st, campaignID, userID, h.table.stats, []uuid.UUID{s.ID})
			if err != nil {
				return nil, err
			}
			// tokens of its start that went to another scene through a link come back: off that scene first, as
			// the start puts them back under their own ids
			back, err := takeBackStartTokens(ctx, q, who, st, s, userID, h.table.stats)
			if err != nil {
				return nil, err
			}
			ended = append(ended, back...)
			// all of them out, then the start's in: updating in place could briefly give two tokens the
			// same number (or character) and trip the scene's unique constraints
			if err := q.ClearSceneTokens(ctx, db.ClearSceneTokensParams{SceneID: sceneID, CampaignID: campaignID}); err != nil {
				return nil, err
			}
			if err := q.RestoreSceneStart(ctx, db.RestoreSceneStartParams{SceneID: sceneID, CampaignID: campaignID, By: userID}); err != nil {
				return nil, err
			}
			e, err := appendEvent(ctx, q, campaignID, userID, nil, draft{typ: SceneReset, audience: AudienceAll,
				sceneID: &s.ID, payload: struct{}{}})
			out.Seq = &e.Seq
			return append(ended, e), err
		})
	}()
	if err != nil {
		writeError(w, r, asSceneNotFound(err, sceneID))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}
