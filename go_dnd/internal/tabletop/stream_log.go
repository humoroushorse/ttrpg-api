package tabletop

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/campaignfeed"
)

// The campaign log on the table's stream: its entries come from the campaign feed, not the table's event log, so
// they have no seq and aren't replayed. A tab that was away reads the entries after its newest
// (GET /campaigns/{id}/log?after=).

// joinLog follows the campaign's feed for the stream; with no feed (tests), nothing comes.
func (t *Table) joinLog(campaignID uuid.UUID) (<-chan campaignfeed.Event, func()) {
	if t == nil || t.feed == nil {
		return nil, func() {}
	}
	events, leave, err := t.feed.Join(campaignID)
	if err != nil {
		return nil, func() {}
	}
	return events, leave
}

// logEvent writes a log event the viewer may see, without who it's for.
func (s *sse) logEvent(v *Viewer, e campaignfeed.Event) {
	if !strings.HasPrefix(e.Type, "log.") || !e.Sees(v.UserID, v.DM()) {
		return
	}
	e.For = nil
	data, err := json.Marshal(e)
	if err != nil {
		return
	}
	s.raw(fmt.Sprintf("event: %s\ndata: %s\n\n", e.Type, data))
}
