package tabletop

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Copying a scene runs a prepared one again, for a second group or a second time (docs/vtt/lld-dnd.md, "Copy
// scene"). Nobody can be on a scene that doesn't exist yet, so the copy logs only scene.created for the DMs: a tab
// that opens it loads its tokens, areas and links like any other scene's.

var copyKeys = []string{"name", "campaign_id", "parent_id", "markers", "with_children", "areas", "spell_areas", "links"}

// maxCopyScenes keeps one copy to one short transaction under the table locks.
const maxCopyScenes = 100

type copyInput struct {
	name         string
	campaignID   *uuid.UUID
	parentID     *uuid.UUID
	markers      string
	withChildren bool
	areas        bool
	spellAreas   bool
	// the scene links with both ends inside the copy
	links bool
}

func readCopyInput(r *http.Request) (copyInput, error) {
	in := copyInput{areas: true, links: true}
	f, err := readFields(r, copyKeys...)
	if err != nil {
		return in, err
	}
	name, present, err := f.text("name", 200, false, false)
	if err != nil {
		return in, err
	}
	if !present {
		return in, httpx.Unprocessable("name: field required")
	}
	in.name = *name
	for _, id := range []struct {
		key string
		dst **uuid.UUID
	}{{"campaign_id", &in.campaignID}, {"parent_id", &in.parentID}} {
		if _, err := f.decode(id.key, id.dst, true); err != nil {
			return in, err
		}
	}
	if _, err := f.decode("markers", &in.markers, false); err != nil {
		return in, err
	}
	if in.markers != "" {
		if err := oneOf("markers", in.markers, "start", "current", "none"); err != nil {
			return in, err
		}
	}
	for _, flag := range []struct {
		key string
		dst *bool
	}{{"with_children", &in.withChildren}, {"areas", &in.areas}, {"spell_areas", &in.spellAreas},
		{"links", &in.links}} {
		if _, err := f.decode(flag.key, flag.dst, false); err != nil {
			return in, err
		}
	}
	return in, nil
}

type copyResult struct {
	Seq    int64       `json:"seq"`
	Scenes []SceneView `json:"scenes"`
}

// CopyVttScene is POST /vtt/scenes/{entity_id}/copy.
func (h *TableRoutes) CopyVttScene(w http.ResponseWriter, r *http.Request, sceneID api.EntityId) {
	ctx := r.Context()
	in, err := readCopyInput(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var out copyResult
	err = func() error {
		sourceID, err := h.sceneCampaign(ctx, sceneID)
		if err != nil {
			return err
		}
		targetID := sourceID
		if in.campaignID != nil {
			targetID = *in.campaignID
		}
		if in.spellAreas && targetID != sourceID {
			return httpx.Unprocessable("spell_areas: only within the same campaign; their casters are its characters")
		}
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
		who, err := require(ctx, q, sourceID, userID, access.ViewTable)
		if err != nil {
			return err
		}
		if targetID != sourceID {
			if _, err := require(ctx, q, targetID, userID, access.ManageScenes); err != nil {
				return err
			}
		}
		st, err := lockBoth(ctx, q, sourceID, targetID, userID)
		if err != nil {
			return err
		}
		if err := requireManage(who, sceneID, st); err != nil {
			return err
		}
		events, scenes, err := copyScenes(ctx, q, in, sceneID, sourceID, targetID, userID)
		if err != nil {
			return constraintError(err)
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		h.table.Publish(ctx, events)
		out = copyResult{Seq: events[len(events)-1].Seq, Scenes: scenes}
		return nil
	}()
	if err != nil {
		writeError(w, r, asSceneNotFound(err, sceneID))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// lockBoth locks both campaigns' tables in id order, so a copy each way between the same two campaigns can't
// deadlock, and returns the source's state for the caller.
func lockBoth(ctx context.Context, q *db.Queries, sourceID, targetID, userID uuid.UUID) (db.LockTableStateRow, error) {
	if sourceID == targetID {
		return lock(ctx, q, sourceID, userID)
	}
	first, second := sourceID, targetID
	if bytes.Compare(first[:], second[:]) > 0 {
		first, second = second, first
	}
	firstState, err := lock(ctx, q, first, userID)
	if err != nil {
		return db.LockTableStateRow{}, err
	}
	secondState, err := lock(ctx, q, second, userID)
	if first == sourceID {
		return firstState, err
	}
	return secondState, err
}

// copyScenes makes the copies, parents first, and the scene.created each one logs in the target campaign.
func copyScenes(ctx context.Context, q *db.Queries, in copyInput, sceneID, sourceID, targetID, userID uuid.UUID) ([]Event, []SceneView, error) {
	root, err := liveScene(ctx, q, sourceID, sceneID)
	if err != nil {
		return nil, nil, err
	}
	if in.parentID != nil {
		if _, err := liveScene(ctx, q, targetID, *in.parentID); err != nil {
			return nil, nil, httpx.Unprocessable("parent_id: no such scene in that campaign")
		}
	}
	if in.markers == "" {
		in.markers = "current"
		if root.StartSavedAt.Valid {
			in.markers = "start"
		}
	}
	order := []db.DndVttScene{root}
	if in.withChildren {
		all, err := q.Scenes(ctx, sourceID)
		if err != nil {
			return nil, nil, err
		}
		order = subtreeOrder(root, all)
	}
	if len(order) > maxCopyScenes {
		return nil, nil, httpx.Unprocessable("with_children: a copy takes at most %d scenes; this has %d", maxCopyScenes, len(order))
	}
	copied := map[uuid.UUID]uuid.UUID{}
	var events []Event
	var scenes []SceneView
	for i, s := range order {
		params := db.CopySceneParams{CampaignID: targetID, ParentID: in.parentID, Name: in.name, SourceID: s.ID, By: userID}
		if i > 0 {
			// inside the copy: its own name and place, under its parent's copy
			parent := copied[*s.ParentID]
			params.ParentID, params.Name, params.SortOrder = &parent, s.Name, &s.SortOrder
		}
		row, err := copyScene(ctx, q, params, s, in, targetID == sourceID)
		if err != nil {
			return nil, nil, err
		}
		copied[s.ID] = row.ID
		view := sceneView(row)
		scenes = append(scenes, view)
		e, err := appendEvent(ctx, q, targetID, userID, nil, draft{typ: SceneCreated, audience: AudienceDMs,
			sceneID: &row.ID, payload: scenePayload{Scene: view}})
		if err != nil {
			return nil, nil, err
		}
		events = append(events, e)
	}
	if in.links {
		sources, copies := make([]uuid.UUID, 0, len(order)), make([]uuid.UUID, 0, len(order))
		for _, s := range order {
			sources, copies = append(sources, s.ID), append(copies, copied[s.ID])
		}
		if _, err := q.CopySceneLinks(ctx, db.CopySceneLinksParams{SourceCampaignID: sourceID, CampaignID: targetID,
			SourceSceneIds: sources, SceneIds: copies, By: userID}); err != nil {
			return nil, nil, err
		}
	}
	return events, scenes, nil
}

// copyScene copies one scene with what's chosen of it; copied markers become its start layout.
func copyScene(ctx context.Context, q *db.Queries, params db.CopySceneParams, source db.DndVttScene, in copyInput, sameCampaign bool) (db.DndVttScene, error) {
	row, err := q.CopyScene(ctx, params)
	if err != nil {
		return db.DndVttScene{}, err
	}
	// markers first: a spell area cast from one keeps it as its caster
	var copied []db.CopySceneMarkersRow
	if in.markers != "none" {
		// a scene inside the copy with no start of its own gives its markers as they are
		fromStart := in.markers == "start" && source.StartSavedAt.Valid
		copied, err = q.CopySceneMarkers(ctx, db.CopySceneMarkersParams{CampaignID: row.CampaignID, SceneID: row.ID,
			KeepControllers: sameCampaign, FromStart: fromStart, SourceID: source.ID, By: params.By})
		if err != nil {
			return db.DndVttScene{}, err
		}
	}
	if in.areas || in.spellAreas {
		sources, tokens := make([]uuid.UUID, len(copied)), make([]uuid.UUID, len(copied))
		for i, m := range copied {
			sources[i], tokens[i] = m.SourceTokenID, m.TokenID
		}
		if _, err := q.CopySceneAreas(ctx, db.CopySceneAreasParams{CampaignID: row.CampaignID, SceneID: row.ID,
			SourceID: source.ID, Areas: in.areas, SpellAreas: in.spellAreas, SourceTokenIds: sources,
			TokenIds: tokens, By: params.By}); err != nil {
			return db.DndVttScene{}, err
		}
	}
	if in.markers == "none" {
		return row, nil
	}
	if err := q.SetLastTokenNumber(ctx, db.SetLastTokenNumberParams{SceneID: row.ID, CampaignID: row.CampaignID}); err != nil {
		return db.DndVttScene{}, err
	}
	if _, err := q.SaveSceneStart(ctx, db.SaveSceneStartParams{SceneID: row.ID, CampaignID: row.CampaignID, By: params.By}); err != nil {
		return db.DndVttScene{}, err
	}
	return q.MarkSceneStartSaved(ctx, db.MarkSceneStartSavedParams{ID: row.ID, CampaignID: row.CampaignID, By: params.By})
}

// subtreeOrder is root and every scene under it, each after its parent, siblings by sort_order then name.
func subtreeOrder(root db.DndVttScene, all []db.DndVttScene) []db.DndVttScene {
	children := map[uuid.UUID][]db.DndVttScene{}
	for _, s := range all {
		if s.ParentID != nil {
			children[*s.ParentID] = append(children[*s.ParentID], s)
		}
	}
	order := []db.DndVttScene{root}
	seen := map[uuid.UUID]bool{root.ID: true}
	for i := 0; i < len(order); i++ {
		level := slices.Clone(children[order[i].ID])
		slices.SortFunc(level, func(a, b db.DndVttScene) int {
			if a.SortOrder != b.SortOrder {
				return int(a.SortOrder - b.SortOrder)
			}
			return strings.Compare(a.Name, b.Name)
		})
		for _, s := range level {
			// a cycle the API never makes still ends
			if !seen[s.ID] {
				seen[s.ID] = true
				order = append(order, s)
			}
		}
	}
	return order
}
