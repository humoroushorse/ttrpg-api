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
	UserID        uuid.UUID   `json:"user_id"`
	Role          string      `json:"role"`
	Seq           int64       `json:"seq"`
	ActiveSceneID *uuid.UUID  `json:"active_scene_id"`
	Scene         *SceneView  `json:"scene"`
	Tokens        []TokenView `json:"tokens"`
	// the scene's areas the viewer may see
	Areas []AreaRecord `json:"areas"`
	// the scene's links the viewer may see; a player gets only their ends on this scene
	Links []LinkRecord `json:"links"`
	// the scene's shared measures the viewer may see, one a user
	Measures []sharedMeasure `json:"measures"`
	// the dice panel's last rolls the viewer may see, newest first, and who rolls the game's dice
	DiceRolls []DiceRollView `json:"dice_rolls"`
	Play      access.Play    `json:"play"`
	// the campaign's time in its world
	Clock   ClockView     `json:"clock"`
	Members []memberScene `json:"members,omitempty"`
	// how characters arrive and who places summons: what the viewer's tools offer
	Settings  TableSettings  `json:"settings"`
	Encounter *EncounterView `json:"encounter"`
	// DMs only
	Curtain *CurtainView `json:"curtain,omitempty"`
	// players: fights on other scenes they play a combatant in, followed from here
	FightsElsewhere []EncounterView `json:"fights_elsewhere,omitempty"`
	// a player behind the curtain: no scene, only their own characters (their cards)
	Curtained    bool        `json:"curtained,omitempty"`
	CharacterIDs []uuid.UUID `json:"character_ids,omitempty"`
	// player view: whom a DM reads it as, and where they really are
	Viewing *viewingView `json:"viewing,omitempty"`
	// the campaign's active spells the caller sees: DMs every one, players their characters'
	ActiveSpells []ActiveSpellRecord `json:"active_spells"`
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
		out, err := h.readState(ctx, h.replica, id, userID, p.Scene, (*string)(p.ViewAs))
		behind := err == nil && p.MinSeq != nil && out.Seq < *p.MinSeq
		if behind || errors.Is(err, errSceneNotRead) {
			out, err = h.readState(ctx, h.master, id, userID, p.Scene, (*string)(p.ViewAs))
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
// scene when it's nil. viewAsParam: a DM reading it as one of the players would, on requested.
func (h *TableRoutes) readState(ctx context.Context, pool *pgxpool.Pool, id, userID uuid.UUID, requested *uuid.UUID,
	viewAsParam *string) (stateView, error) {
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
	view, err := viewAs(ctx, q, who, userID, viewAsParam)
	if err != nil {
		return stateView{}, err
	}
	if view != nil {
		if requested == nil {
			return stateView{}, httpx.Unprocessable("scene: required with view_as, the scene to see")
		}
		userID, who = view.UserID, view.Campaign
	}
	viewer, st, err := tableViewer(ctx, q, id, userID, who)
	if err != nil {
		return stateView{}, err
	}
	var seen *viewingView
	if view != nil {
		where := view.on(viewer, st, *requested)
		seen = &where
	}
	out := stateView{UserID: userID, Viewing: seen, Role: string(who.Role), Seq: st.LastSeq, Tokens: []TokenView{}, Areas: []AreaRecord{}, Links: []LinkRecord{},
		Measures: []sharedMeasure{},
		Settings: parseTableSettings(st.Settings)}
	if out.ActiveSpells, err = sceneActiveSpells(ctx, q, viewer, id); err != nil {
		return stateView{}, err
	}
	out.Play = who.Play
	if out.Clock, err = campaignClock(ctx, q, who.Play, id); err != nil {
		return stateView{}, err
	}
	if out.DiceRolls, err = diceRolls(ctx, q, viewer, id); err != nil {
		return stateView{}, err
	}
	if viewer.Curtained() {
		out.Curtained, out.CharacterIDs = true, viewer.ownCharacters()
		return out, nil
	}
	if viewer.DM() {
		lifted, err := q.CurtainLifted(ctx, id)
		if err != nil {
			return stateView{}, err
		}
		out.Curtain = &CurtainView{Down: st.Curtain, LiftedUserIDs: lifted}
		out.ActiveSceneID = st.ActiveSceneID
		moved, err := q.MemberScenes(ctx, id)
		if err != nil {
			return stateView{}, err
		}
		for _, m := range moved {
			out.Members = append(out.Members, memberScene{UserID: m.UserID, SceneID: m.SceneID})
		}
	}
	if err := viewer.loadFights(ctx, q, id); err != nil {
		return stateView{}, err
	}
	for _, elsewhere := range viewer.fightScenesElsewhere() {
		fight, err := sceneFight(ctx, q, viewer, id, elsewhere, nil)
		if err != nil {
			return stateView{}, err
		}
		if fight != nil {
			out.FightsElsewhere = append(out.FightsElsewhere, *fight)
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
	areas, err := q.SceneAreas(ctx, db.SceneAreasParams{SceneID: *sceneID, CampaignID: id})
	if err != nil {
		return stateView{}, err
	}
	for _, row := range areas {
		if a, ok := viewer.Area(areaRecord(row)); ok {
			out.Areas = append(out.Areas, a)
		}
	}
	if out.Links, err = sceneLinks(ctx, q, viewer, id, *sceneID); err != nil {
		return stateView{}, err
	}
	if out.Measures, err = sceneMeasures(ctx, q, viewer, id, *sceneID); err != nil {
		return stateView{}, err
	}
	// in the same snapshot as the tokens
	out.Encounter, err = sceneFight(ctx, q, viewer, id, *sceneID, records)
	if err != nil {
		return stateView{}, err
	}
	return out, nil
}

// sceneFight is the scene's fight as viewer may see it, nil when none is running. records: the scene's tokens,
// read here when nil.
func sceneFight(ctx context.Context, q *db.Queries, viewer *Viewer, campaignID, sceneID uuid.UUID,
	records map[uuid.UUID]TokenRecord) (*EncounterView, error) {
	enc, err := q.SceneEncounter(ctx, db.SceneEncounterParams{SceneID: sceneID, CampaignID: campaignID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if records == nil {
		rows, err := q.SceneTokens(ctx, sceneID)
		if err != nil {
			return nil, err
		}
		records = make(map[uuid.UUID]TokenRecord, len(rows))
		for _, row := range rows {
			records[row.ID] = tokenRecordFromList(row)
		}
	}
	if err := combatantTokensElsewhere(ctx, q, enc, records); err != nil {
		return nil, err
	}
	knownBy := viewer.UserID
	if viewer.DM() {
		knownBy = uuid.Nil
	}
	combatants, err := q.Combatants(ctx, db.CombatantsParams{UserID: knownBy, EncounterID: enc.ID})
	if err != nil {
		return nil, err
	}
	return viewer.Encounter(enc, combatants, records), nil
}
