package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/pkg/logging"
)

// replaying more than this means the tab is better off loading the state again. The heartbeat and the
// stream's lifetime come from config (TABLE_STREAM_HEARTBEAT, TABLE_STREAM_MAX_AGE).
const replayLimit = 1000

// StreamVttEvents is GET /vtt/campaigns/{entity_id}/events: server-sent events for the whole campaign,
// built for the caller, or for the player a DM views the table as (view_as, on scene). It replays what they
// missed from the log (from the primary), then follows the hub.
func (h *TableRoutes) StreamVttEvents(w http.ResponseWriter, r *http.Request, id api.EntityId, p api.StreamVttEventsParams) {
	ctx := r.Context()
	logger := logging.FromContext(ctx)
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		writeError(w, r, err)
		return
	}
	after, err := streamAfter(r, p)
	if err != nil {
		writeError(w, r, err)
		return
	}
	q := db.New(h.master)
	who, err := require(ctx, q, id, userID, access.ViewTable)
	if err != nil {
		writeError(w, r, err)
		return
	}
	viewer, st, err := streamViewer(ctx, q, id, userID, who, p)
	if err != nil {
		writeError(w, r, err)
		return
	}
	oldest, err := q.OldestSeq(ctx, id)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if err := viewer.loadFights(ctx, q, id); err != nil {
		writeError(w, r, err)
		return
	}
	// a player view writes nothing: the player's own stream records what they've seen
	if err := h.loadKnownCombatants(ctx, viewer, id, viewer.Pinned == nil); err != nil {
		writeError(w, r, err)
		return
	}

	// the server's read and write timeouts would cut the stream: clear them for this response only
	rc := http.NewResponseController(w)
	for _, clear := range []func(time.Time) error{rc.SetReadDeadline, rc.SetWriteDeadline} {
		if err := clear(time.Time{}); err != nil {
			logger.Warn("table stream can't clear its deadline; it will be cut by the server timeout", "error", err)
		}
	}
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("X-Accel-Buffering", "no") // nginx ingress: don't buffer
	w.WriteHeader(http.StatusOK)
	s := &sse{w: w, rc: rc}
	// a random wait per stream: when a pod shuts down, its streams (about 5k at peak) come back spread
	// over the range instead of all at once, each costing a handful of queries on the primary
	retry := h.cfg.StreamRetryMin + rand.N(h.cfg.StreamRetryMax-h.cfg.StreamRetryMin+1)
	s.raw(fmt.Sprintf("retry: %d\n\n", retry.Milliseconds()))

	switch {
	case after > st.LastSeq:
		s.send(reloadMessage("ahead of the log"))
		return
	case oldest > 0 && after+1 < oldest:
		s.send(reloadMessage("past the log's history"))
		return
	// a replay from before the curtain changed would be built as the player is now, on the other side of it
	case !viewer.DM() && after < st.CurtainSeq:
		s.send(reloadMessage("the curtain changed"))
		return
	}

	listener, err := h.table.hub.Join(ctx, id)
	if err != nil {
		return // shutting down: the tab reconnects to another pod
	}
	defer h.table.hub.Leave(id, listener)
	logEvents, leaveLog := h.table.joinLog(id)
	defer leaveLog()

	// replay after joining, so nothing committed in between is missed
	missed, err := db.New(h.master).EventsAfter(ctx, db.EventsAfterParams{CampaignID: id, AfterSeq: after, MaxEvents: replayLimit})
	if err != nil {
		logger.Error("table stream replay failed", "error", err)
		return
	}
	if len(missed) == replayLimit {
		s.send(reloadMessage("too far behind"))
		return
	}
	last := after
	apply := func(e Event) bool {
		if viewer.NeedsCharacters(e) {
			if rows, err := db.New(h.master).CampaignCharacterEditors(ctx,
				db.CampaignCharacterEditorsParams{CampaignID: id, UserID: viewer.UserID}); err == nil {
				viewer.SetCharacters(rows)
			}
		}
		scene := viewer.Current()
		outs, action := viewer.Apply(e)
		// arriving wrote their rows for the new scene's fight
		if now := viewer.Current(); !sameID(scene, now) {
			if err := h.loadKnownCombatants(ctx, viewer, id, false); err != nil {
				logger.Warn("table stream couldn't load the fight's known combatants", "error", err)
			}
		}
		for _, o := range outs {
			s.send(o)
		}
		switch action {
		case ReloadAndClose:
			s.send(reloadMessage("your role changed"))
			return false
		case ReloadForCurtain:
			s.send(reloadMessage("the curtain changed"))
			return false
		case Close:
			return false
		}
		return s.err == nil
	}
	for _, row := range missed {
		last = row.Seq
		if !apply(eventFromRow(id, row)) {
			return
		}
	}
	s.flush()

	// up to a sixth longer than the max age, so a deploy's reconnects spread out
	age := h.cfg.StreamMaxAge + rand.N(h.cfg.StreamMaxAge/6+1)
	if expires, ok := sessionExpiry(r); ok {
		age = min(age, time.Until(expires))
	}
	end := time.NewTimer(age)
	defer end.Stop()
	beat := time.NewTicker(h.cfg.Heartbeat)
	defer beat.Stop()
	for s.err == nil {
		select {
		case <-ctx.Done():
			return
		case <-listener.Gone():
			return
		case <-end.C:
			return // the session ended (or the stream is old): EventSource reconnects, signed in again
		case <-beat.C:
			s.raw(": keep-alive\n\n")
		case e := <-listener.Live:
			if o, ok := viewer.Live(e); ok {
				s.send(o)
			}
		case e := <-logEvents:
			s.logEvent(viewer, e)
		case e := <-listener.Events:
			if e.Seq <= last {
				continue // replayed already
			}
			if e.Seq != last+1 {
				s.send(reloadMessage("missed events"))
				return
			}
			last = e.Seq
			if !apply(e) {
				return
			}
		}
		s.flush()
	}
}

// streamAfter is where to replay from: Last-Event-ID (a reconnect) wins over ?after= (the seq from the
// state).
func streamAfter(r *http.Request, p api.StreamVttEventsParams) (int64, error) {
	if raw := strings.TrimSpace(r.Header.Get("Last-Event-ID")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return 0, httpx.Unprocessable("Last-Event-ID must be a seq")
		}
		return n, nil
	}
	if p.After == nil {
		return 0, httpx.Unprocessable("after: the seq from the state is required")
	}
	if *p.After < 0 {
		return 0, httpx.Unprocessable("after can't be negative")
	}
	return *p.After, nil
}

// sessionExpiry is when the caller's access token expires. The auth middleware already verified it;
// this only reads its exp.
func sessionExpiry(r *http.Request) (time.Time, bool) {
	raw := ""
	if parts := strings.SplitN(r.Header.Get("Authorization"), " ", 2); len(parts) == 2 && strings.EqualFold(parts[0], "bearer") {
		raw = parts[1]
	} else if c, err := r.Cookie("access_token"); err == nil {
		raw = c.Value
	}
	if raw == "" {
		return time.Time{}, false
	}
	var claims jwt.RegisteredClaims
	if _, _, err := jwt.NewParser().ParseUnverified(raw, &claims); err != nil || claims.ExpiresAt == nil {
		return time.Time{}, false
	}
	return claims.ExpiresAt.Time, true
}

// sse writes server-sent events, keeping the first write error.
type sse struct {
	w   http.ResponseWriter
	rc  *http.ResponseController
	err error
}

func (s *sse) raw(text string) {
	if s.err == nil {
		_, s.err = fmt.Fprint(s.w, text)
	}
}

func (s *sse) send(o Outgoing) {
	if s.err != nil {
		return
	}
	data, err := json.Marshal(o.Data)
	if err != nil {
		s.err = err
		return
	}
	if o.Seq > 0 {
		s.raw(fmt.Sprintf("id: %d\n", o.Seq))
	}
	// JSON has no raw newlines, so data is one line
	s.raw(fmt.Sprintf("event: %s\ndata: %s\n\n", o.Type, data))
	if o.Type == Reload {
		s.flush()
	}
}

func (s *sse) flush() {
	if s.err == nil {
		if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			s.err = err
		}
	}
}

// streamViewer is the viewer the stream is built for: the caller, or the player a DM views the table as, pinned
// to the scene the DM has open.
func streamViewer(ctx context.Context, q *db.Queries, id, userID uuid.UUID, who access.Campaign,
	p api.StreamVttEventsParams) (*Viewer, db.TableStateRow, error) {
	view, err := viewAs(ctx, q, who, userID, (*string)(p.ViewAs))
	if err != nil {
		return nil, db.TableStateRow{}, err
	}
	if view == nil {
		if p.Scene != nil {
			return nil, db.TableStateRow{}, httpx.Unprocessable("scene: only with view_as")
		}
		return tableViewer(ctx, q, id, userID, who)
	}
	if p.Scene == nil {
		return nil, db.TableStateRow{}, httpx.Unprocessable("scene: required with view_as, the scene to see")
	}
	if _, err := liveScene(ctx, q, id, *p.Scene); err != nil {
		return nil, db.TableStateRow{}, err
	}
	viewer, st, err := tableViewer(ctx, q, id, view.UserID, view.Campaign)
	if err != nil {
		return nil, st, err
	}
	view.on(viewer, st, *p.Scene)
	return viewer, st, nil
}

// loadKnownCombatants: the viewer's scene's, and those of fights they're in on other scenes. On connect it
// first records the ones visible now on their scene, so a reload or a new tab remembers them.
func (h *TableRoutes) loadKnownCombatants(ctx context.Context, v *Viewer, campaignID uuid.UUID, connecting bool) error {
	v.KnownCombatants = map[uuid.UUID]bool{}
	scene := v.Current()
	if v.DM() {
		return nil
	}
	q := db.New(h.master)
	if connecting && scene != nil {
		userID := v.UserID
		if err := q.RecordKnownCombatants(ctx, db.RecordKnownCombatantsParams{By: userID, SceneID: *scene,
			CampaignID: campaignID, UserID: &userID}); err != nil {
			return err
		}
	}
	scenes := v.fightScenesElsewhere()
	if scene != nil {
		scenes = append(scenes, *scene)
	}
	for _, sceneID := range scenes {
		ids, err := q.KnownCombatants(ctx, db.KnownCombatantsParams{UserID: v.UserID, SceneID: sceneID, CampaignID: campaignID})
		if err != nil {
			return err
		}
		for _, id := range ids {
			v.KnownCombatants[id] = true
		}
	}
	return nil
}
