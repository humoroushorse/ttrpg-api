package tabletop

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

type memberScene struct {
	UserID  uuid.UUID `json:"user_id"`
	SceneID uuid.UUID `json:"scene_id"`
}

type stateView struct {
	// the caller's dnd.user id, as events name them (actor_id, a ping's user_id)
	UserID        uuid.UUID     `json:"user_id"`
	Role          string        `json:"role"`
	Seq           int64         `json:"seq"`
	ActiveSceneID *uuid.UUID    `json:"active_scene_id"`
	Scene         *SceneView    `json:"scene"`
	Tokens        []TokenView   `json:"tokens"`
	Members       []memberScene `json:"members,omitempty"`
	// how characters arrive and who places summons: what the viewer's tools offer
	Settings  TableSettings  `json:"settings"`
	Encounter *EncounterView `json:"encounter"`
}

// errSceneNotRead: the scene asked for (?scene=) isn't in the snapshot. Trashed, never made, or made a
// moment ago and not on the replica yet.
var errSceneNotRead = errors.New("the scene asked for isn't in the snapshot")

// ReadVttState is GET /vtt/campaigns/{entity_id}/state: one snapshot (repeatable read), so the tokens
// and the seq to stream from agree. It reads the replica, and reads again from the primary when the
// replica is behind what the caller has already seen (min_seq) or doesn't have the scene asked for. A
// tab reloading because of event 42 that got a state from before 42 would replay 42 and reload again,
// round after round until the replica caught up; and a DM opening the scene they just made would be told
// it doesn't exist.
func (h *TableRoutes) ReadVttState(w http.ResponseWriter, r *http.Request, id api.EntityId, p api.ReadVttStateParams) {
	ctx := r.Context()
	out, err := func() (stateView, error) {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return stateView{}, err
		}
		if p.MinSeq != nil && *p.MinSeq < 0 {
			return stateView{}, httpx.Unprocessable("min_seq can't be negative")
		}
		out, err := h.readState(ctx, h.replica, id, userID, p.Scene)
		behind := err == nil && p.MinSeq != nil && out.Seq < *p.MinSeq
		if behind || errors.Is(err, errSceneNotRead) {
			out, err = h.readState(ctx, h.master, id, userID, p.Scene)
		}
		if errors.Is(err, errSceneNotRead) {
			err = sceneNotFound(*p.Scene)
		}
		return out, err
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// readState is the table as userID may see it, in one snapshot of pool: requested, or their current
// scene when it's nil.
func (h *TableRoutes) readState(ctx context.Context, pool *pgxpool.Pool, id, userID uuid.UUID, requested *uuid.UUID) (stateView, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return stateView{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // read-only
	q := db.New(tx)
	who, err := require(ctx, q, id, userID, access.ViewTable)
	if err != nil {
		return stateView{}, err
	}
	st, err := tableState(ctx, q, id, userID)
	if err != nil {
		return stateView{}, err
	}
	characters, err := q.CampaignCharacterEditors(ctx, db.CampaignCharacterEditorsParams{CampaignID: id, UserID: userID})
	if err != nil {
		return stateView{}, err
	}
	viewer := NewViewer(userID, who, st.ActiveSceneID, st.MemberSceneID, characters)
	viewer.Table = parseTableSettings(st.Settings)
	out := stateView{UserID: userID, Role: string(who.Role), Seq: st.LastSeq, Tokens: []TokenView{},
		Settings: parseTableSettings(st.Settings)}
	if viewer.DM() {
		out.ActiveSceneID = st.ActiveSceneID
		moved, err := q.MemberScenes(ctx, id)
		if err != nil {
			return stateView{}, err
		}
		for _, m := range moved {
			out.Members = append(out.Members, memberScene{UserID: m.UserID, SceneID: m.SceneID})
		}
	}
	sceneID := viewer.Current()
	if requested != nil {
		sceneID = requested
	}
	if sceneID == nil {
		return out, nil // no active scene yet: the table waits for the DM
	}
	if err := who.RequireScene(*sceneID, viewer.Current()); err != nil {
		return stateView{}, err
	}
	s, err := liveScene(ctx, q, id, *sceneID)
	var nf *httpx.Error
	if requested != nil && errors.As(err, &nf) && nf.Status == http.StatusNotFound {
		return stateView{}, errSceneNotRead
	}
	if err != nil {
		return stateView{}, err
	}
	scene := viewer.Scene(sceneView(s))
	out.Scene = &scene
	rows, err := q.SceneTokens(ctx, *sceneID)
	if err != nil {
		return stateView{}, err
	}
	records := make(map[uuid.UUID]TokenRecord, len(rows))
	for _, row := range rows {
		rec := tokenRecordFromList(row)
		records[rec.ID] = rec
		if t, ok := viewer.Token(rec); ok {
			out.Tokens = append(out.Tokens, t)
		}
	}
	// in the same snapshot as the tokens
	enc, err := q.SceneEncounter(ctx, db.SceneEncounterParams{SceneID: *sceneID, CampaignID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return stateView{}, err
	}
	knownBy := userID
	if viewer.DM() {
		knownBy = uuid.Nil
	}
	combatants, err := q.Combatants(ctx, db.CombatantsParams{UserID: knownBy, EncounterID: enc.ID})
	if err != nil {
		return stateView{}, err
	}
	out.Encounter = viewer.Encounter(enc, combatants, records)
	return out, nil
}
