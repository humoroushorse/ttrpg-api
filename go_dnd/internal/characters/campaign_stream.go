package characters

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	api "github.com/humoroushorse/go_dnd/api/generated"
	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	"github.com/humoroushorse/go_dnd/pkg/logging"

	db "github.com/humoroushorse/go_dnd/internal/repository/characters"
)

// The campaign's own stream (internal/campaignfeed): server-sent events for its members, kept nowhere. A log entry
// reaches only its audience (campaignfeed.Event.Sees).

const (
	// a comment this often keeps proxies from closing a quiet stream
	campaignHeartbeat = 25 * time.Second
	// then the stream ends and the browser reconnects, which checks again that the caller is still a member
	campaignStreamMaxAge = 30 * time.Minute
	campaignStreamRetry  = 3 * time.Second
)

// StreamCampaignEvents is GET /campaigns/{entity_id}/events.
func (h *CharacterRoutes) StreamCampaignEvents(w http.ResponseWriter, r *http.Request, id api.EntityId) {
	ctx := r.Context()
	logger := logging.FromContext(ctx)
	userID, err := h.users.CurrentUserID(ctx)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	who, err := requireCampaign(ctx, db.New(h.replica), id, userID, access.ViewCampaign)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	dm := who.Role == access.DM
	events, leave, err := h.feed.Join(id)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	defer leave()
	// the server's read and write timeouts would cut the stream: clear them for this response only
	rc := http.NewResponseController(w)
	for _, clear := range []func(time.Time) error{rc.SetReadDeadline, rc.SetWriteDeadline} {
		if err := clear(time.Time{}); err != nil {
			logger.Warn("campaign stream can't clear its deadline; it will be cut by the server timeout", "error", err)
		}
	}
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache, no-transform")
	header.Set("X-Accel-Buffering", "no") // nginx ingress: don't buffer
	w.WriteHeader(http.StatusOK)
	write := func(text string) bool {
		if _, err := fmt.Fprint(w, text); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !write(fmt.Sprintf("retry: %d\n: open\n\n", campaignStreamRetry.Milliseconds())) {
		return
	}
	heartbeat := time.NewTicker(campaignHeartbeat)
	defer heartbeat.Stop()
	maxAge := time.NewTimer(campaignStreamMaxAge)
	defer maxAge.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-maxAge.C:
			return
		case <-heartbeat.C:
			if !write(": ping\n\n") {
				return
			}
		case e := <-events:
			if !e.Sees(userID, dm) {
				continue
			}
			e.For = nil
			data, err := json.Marshal(e)
			if err != nil {
				logger.Error("campaign event unwritable", "error", err)
				continue
			}
			// JSON has no raw newlines, so data is one line
			if !write(fmt.Sprintf("event: %s\ndata: %s\n\n", e.Type, data)) {
				return
			}
		}
	}
}
