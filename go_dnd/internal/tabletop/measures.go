package tabletop

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Shared measures (docs/vtt/lld-core.md, "Measures"): the one measure each user shows everyone on its scene, kept
// until they clear it (or a DM does), show another, or leave the scene. One being dragged goes out live, like a ping,
// and isn't kept. A DM's goes out without its warnings, which could name a monster the players don't see.
const (
	MeasureShow  = "measure.show"
	MeasureClear = "measure.clear"
	MeasureDrag  = "measure.drag"

	MeasureShown   = "measure.shown"
	MeasureCleared = "measure.cleared"
	// live, never saved; a null measure: the drag ended without keeping one
	MeasureDragged = "measure.dragged"
)

var measureCommandFields = map[string][]string{
	MeasureShow:  {"measure", "audience"},
	MeasureClear: {"user_id"},
	MeasureDrag:  {"measure", "audience"},
}

var measureKinds = []string{"squares", "terrain", "path", "ruler", "circle", "cone", "square"}

const (
	maxMeasureStops   = 20
	maxMeasurePath    = 2_000
	maxMeasureBlocked = 500
	maxMeasureWarning = 200
	// a path's footprint, in cells
	maxMeasureSize = 10
	// a dragged measure's updates a second, and the burst a drag starts with (the client sends about 10 a second)
	measureDragsPerSecond = 15
	measureDragBurst      = 30
)

type measurePoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// MeasureRecord is a measure as the client draws it (VttMeasure), with only the fields it knows.
type MeasureRecord struct {
	Kind  string         `json:"kind"`
	From  measurePoint   `json:"from"`
	To    measurePoint   `json:"to"`
	Stops []measurePoint `json:"stops,omitempty"`
	// a path's squares; empty (not absent): there's no way there
	Via     *[]measurePoint `json:"via,omitempty"`
	Size    *float64        `json:"size,omitempty"`
	Blocked []measurePoint  `json:"blocked,omitempty"`
	Warning *string         `json:"warning,omitempty"`
}

// sharedMeasure is a measure.shown or measure.dragged payload, and a measure in the state.
type sharedMeasure struct {
	UserID uuid.UUID `json:"user_id"`
	// who drew it, as the others see it
	Name    string         `json:"name"`
	Measure *MeasureRecord `json:"measure"`
	// everyone, or dms: its owner and the DMs
	Audience string `json:"audience,omitempty"`
}

type measureClearedPayload struct {
	UserID uuid.UUID `json:"user_id"`
}

// checkMeasure keeps a measure to what it may be on a scene width × height: a known kind, points on the scene (shapes
// may reach past its edge), and the parts each kind has, within their limits. A DM's loses its warnings.
func checkMeasure(in MeasureRecord, width, height int32, dm bool) (MeasureRecord, error) {
	if err := oneOf("measure.kind", in.Kind, measureKinds...); err != nil {
		return in, err
	}
	w, h := float64(width), float64(height)
	onScene := func(key string, p measurePoint) error {
		return firstErr(finite(key+".x", p.X, 0, w), finite(key+".y", p.Y, 0, h))
	}
	nearScene := func(key string, p measurePoint) error {
		return firstErr(finite(key+".x", p.X, -w, 2*w), finite(key+".y", p.Y, -h, 2*h))
	}
	wholeOnScene := func(key string, points []measurePoint, most int) error {
		if len(points) > most {
			return httpx.Unprocessable("%s: at most %d", key, most)
		}
		for _, p := range points {
			if p.X != math.Trunc(p.X) || p.Y != math.Trunc(p.Y) || p.X >= w || p.Y >= h {
				return httpx.Unprocessable("%s: whole cells on the scene", key)
			}
			if err := onScene(key, p); err != nil {
				return err
			}
		}
		return nil
	}
	if err := firstErr(onScene("measure.from", in.From), nearScene("measure.to", in.To)); err != nil {
		return in, err
	}
	stepped := slices.Contains([]string{"squares", "terrain", "path", "ruler"}, in.Kind)
	if len(in.Stops) > 0 && !stepped {
		return in, httpx.Unprocessable("measure.stops: only steps, a path and a ruler have them")
	}
	if len(in.Stops) > maxMeasureStops {
		return in, httpx.Unprocessable("measure.stops: at most %d", maxMeasureStops)
	}
	for _, stop := range in.Stops {
		if err := nearScene("measure.stops", stop); err != nil {
			return in, err
		}
	}
	if in.Kind != "path" && (in.Via != nil || in.Size != nil) {
		return in, httpx.Unprocessable("measure.via, measure.size: only a path has them")
	}
	if in.Via != nil {
		if err := wholeOnScene("measure.via", *in.Via, maxMeasurePath); err != nil {
			return in, err
		}
	}
	if in.Size != nil {
		if err := finite("measure.size", *in.Size, 0.5, maxMeasureSize); err != nil {
			return in, err
		}
	}
	if dm {
		in.Blocked, in.Warning = nil, nil
		return in, nil
	}
	if (len(in.Blocked) > 0 || in.Warning != nil) && in.Kind != "squares" && in.Kind != "terrain" {
		return in, httpx.Unprocessable("measure.blocked, measure.warning: only steps have them")
	}
	if err := wholeOnScene("measure.blocked", in.Blocked, maxMeasureBlocked); err != nil {
		return in, err
	}
	if in.Warning != nil {
		warning := strings.TrimSpace(*in.Warning)
		if utf8.RuneCountInString(warning) > maxMeasureWarning {
			return in, httpx.Unprocessable("measure.warning: at most %d characters", maxMeasureWarning)
		}
		in.Warning = &warning
	}
	return in, nil
}

// measureIn is the command's measure, checked for its scene.
func (c *command) measureIn() (MeasureRecord, error) {
	var in MeasureRecord
	if present, err := c.f.decode("measure", &in, false); err != nil || !present {
		return in, firstErr(err, httpx.Unprocessable("measure: field required"))
	}
	return checkMeasure(in, c.scene.WidthCells, c.scene.HeightCells, c.viewer.DM())
}

// showMeasure keeps the caller's measure on the scene, clearing the one they had on another. Shown to the DMs only,
// it's cleared for everyone first, so players drop one they were shown before.
func (c *command) showMeasure() ([]Event, error) {
	m, err := c.measureIn()
	if err != nil {
		return nil, err
	}
	audience, err := c.f.shareField(ShareEveryone, ShareDMs)
	if err != nil {
		return nil, err
	}
	before, err := c.q.MeasureScene(c.ctx, db.MeasureSceneParams{CampaignID: c.scene.CampaignID, UserID: c.userID})
	if err != nil {
		return nil, err
	}
	saved, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if err := c.q.ShowMeasure(c.ctx, db.ShowMeasureParams{CampaignID: c.scene.CampaignID, UserID: c.userID,
		SceneID: c.scene.ID, Measure: saved, Audience: audience, By: c.userID}); err != nil {
		return nil, err
	}
	var events []Event
	for _, sceneID := range before {
		if sceneID == c.scene.ID && audience == AudienceAll {
			continue
		}
		e, err := measureCleared(c.ctx, c.q, c.scene.CampaignID, c.userID, c.userID, sceneID)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	name, err := userName(c.ctx, c.q, c.userID)
	if err != nil {
		return nil, err
	}
	e, err := c.event(draft{typ: MeasureShown, audience: audience,
		payload: sharedMeasure{UserID: c.userID, Name: name, Measure: &m, Audience: audienceShare(audience)}})
	return append(events, e), err
}

// clearMeasure takes away the caller's measure, or with user_id a DM's pick of anyone's. Nothing to clear: no event.
func (c *command) clearMeasure() ([]Event, error) {
	whose := c.userID
	if _, err := c.f.decode("user_id", &whose, false); err != nil {
		return nil, err
	}
	if whose != c.userID && !c.viewer.DM() {
		return nil, httpx.Forbidden("only a DM clears someone else's measure")
	}
	scenes, err := c.q.ClearMeasure(c.ctx, db.ClearMeasureParams{CampaignID: c.scene.CampaignID, UserID: whose})
	if err != nil {
		return nil, err
	}
	var events []Event
	for _, sceneID := range scenes {
		e, err := measureCleared(c.ctx, c.q, c.scene.CampaignID, c.userID, whose, sceneID)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// measureCleared logs that whose measure on the scene is gone.
func measureCleared(ctx context.Context, q *db.Queries, campaignID, by, whose, sceneID uuid.UUID) (Event, error) {
	return appendEvent(ctx, q, campaignID, by, nil, draft{typ: MeasureCleared, audience: AudienceAll,
		sceneID: &sceneID, payload: measureClearedPayload{UserID: whose}})
}

// measureGone is a measure cleared as the table moved on: whose, and the scene it was on.
type measureGone struct {
	userID, sceneID uuid.UUID
}

// measuresCleared logs each measure gone.
func measuresCleared(ctx context.Context, q *db.Queries, campaignID, by uuid.UUID, gone []measureGone) ([]Event, error) {
	events := make([]Event, 0, len(gone))
	for _, g := range gone {
		e, err := measureCleared(ctx, q, campaignID, by, g.userID, g.sceneID)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// clearMeasuresOffScene: everyone goes to the scene (null: none), so every measure elsewhere goes.
func clearMeasuresOffScene(ctx context.Context, q *db.Queries, campaignID, by uuid.UUID, keep *uuid.UUID) ([]Event, error) {
	rows, err := q.ClearMeasuresOffScene(ctx, db.ClearMeasuresOffSceneParams{CampaignID: campaignID, KeepSceneID: keep})
	if err != nil {
		return nil, err
	}
	gone := make([]measureGone, len(rows))
	for i, row := range rows {
		gone[i] = measureGone{row.UserID, row.SceneID}
	}
	return measuresCleared(ctx, q, campaignID, by, gone)
}

// clearMemberMeasure: a member goes to the scene (null: leaves the table), so their measure elsewhere goes.
func clearMemberMeasure(ctx context.Context, q *db.Queries, campaignID, by, memberID uuid.UUID, keep *uuid.UUID) ([]Event, error) {
	rows, err := q.ClearMemberMeasureOffScene(ctx, db.ClearMemberMeasureOffSceneParams{CampaignID: campaignID,
		UserID: memberID, KeepSceneID: keep})
	if err != nil {
		return nil, err
	}
	gone := make([]measureGone, len(rows))
	for i, row := range rows {
		gone[i] = measureGone{row.UserID, row.SceneID}
	}
	return measuresCleared(ctx, q, campaignID, by, gone)
}

// clearScenesMeasures: the scenes are going to the trash, and their measures with them.
func clearScenesMeasures(ctx context.Context, q *db.Queries, campaignID, by uuid.UUID, sceneIDs []uuid.UUID) ([]Event, error) {
	rows, err := q.ClearScenesMeasures(ctx, db.ClearScenesMeasuresParams{CampaignID: campaignID, Ids: sceneIDs})
	if err != nil {
		return nil, err
	}
	gone := make([]measureGone, len(rows))
	for i, row := range rows {
		gone[i] = measureGone{row.UserID, row.SceneID}
	}
	return measuresCleared(ctx, q, campaignID, by, gone)
}

// userName is the name the others see by a user's measure.
func userName(ctx context.Context, q *db.Queries, userID uuid.UUID) (string, error) {
	name, err := q.UserName(ctx, userID)
	if err != nil || name == nil || *name == "" {
		return "Someone", err
	}
	return *name, nil
}

// sceneMeasures are the scene's shared measures the viewer may see, for the state. A curtained player gets none (no
// scene at all).
func sceneMeasures(ctx context.Context, q *db.Queries, viewer *Viewer, campaignID, sceneID uuid.UUID) ([]sharedMeasure, error) {
	rows, err := q.SceneMeasures(ctx, db.SceneMeasuresParams{CampaignID: campaignID, SceneID: sceneID})
	if err != nil {
		return nil, err
	}
	out := make([]sharedMeasure, 0, len(rows))
	for _, row := range rows {
		var m MeasureRecord
		if json.Unmarshal(row.Measure, &m) != nil {
			continue
		}
		if row.Audience != AudienceAll && row.UserID != viewer.UserID && !viewer.DM() {
			continue
		}
		name := "Someone"
		if row.Username != nil && *row.Username != "" {
			name = *row.Username
		}
		out = append(out, sharedMeasure{UserID: row.UserID, Name: name, Measure: &m, Audience: audienceShare(row.Audience)})
	}
	return out, nil
}

// measureDrag sends the caller's measure as it's dragged, live and never saved, to everyone on the scene: as a
// ping is, but up to measureDragsPerSecond. A null measure: the drag ended without keeping one.
func (h *TableRoutes) measureDrag(w http.ResponseWriter, r *http.Request, campaignID, sceneID uuid.UUID, f fields) {
	ctx := r.Context()
	err := func() error {
		userID, err := h.users.CurrentUserID(ctx)
		if err != nil {
			return err
		}
		q := db.New(h.replica)
		who, err := require(ctx, q, campaignID, userID, access.ViewTable)
		if err != nil {
			return err
		}
		st, err := tableState(ctx, q, campaignID, userID)
		if err != nil {
			return err
		}
		if err := who.RequireScene(sceneID, current(db.LockTableStateRow(st))); err != nil {
			return err
		}
		viewer := &Viewer{Campaign: who, Curtain: st.Curtain, Lifted: st.CurtainLifted}
		if viewer.Curtained() {
			return httpx.Forbidden("the DM's curtain is down")
		}
		scene, err := liveScene(ctx, q, campaignID, sceneID)
		if err != nil {
			return err
		}
		var in *MeasureRecord
		if present, err := f.decode("measure", &in, true); err != nil || !present {
			return firstErr(err, httpx.Unprocessable("measure: field required (null for none)"))
		}
		if in != nil {
			checked, err := checkMeasure(*in, scene.WidthCells, scene.HeightCells, viewer.DM())
			if err != nil {
				return err
			}
			in = &checked
		}
		audience, err := f.shareField(ShareEveryone, ShareDMs)
		if err != nil {
			return err
		}
		if !h.measureDrags.allow(userID, time.Now()) {
			return httpx.TooManyRequests("too many measure updates; slow down")
		}
		name, err := userName(ctx, q, userID)
		if err != nil {
			return err
		}
		payload, _ := jsonMarshal(sharedMeasure{UserID: userID, Name: name, Measure: in, Audience: audienceShare(audience)})
		h.table.hub.PublishLive(ctx, Event{CampaignID: campaignID, SceneID: &sceneID, Type: MeasureDragged,
			Audience: audience, Payload: payload, ActorID: &userID, CreatedAt: time.Now().UTC()})
		return nil
	}()
	if err != nil {
		writeError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, seqResult{})
}
