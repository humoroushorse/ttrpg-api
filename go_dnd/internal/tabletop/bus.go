package tabletop

import (
	"fmt"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/bus"
)

// Bus and Subscription are the pods' message bus (internal/bus).
type (
	Bus          = bus.Bus
	Subscription = bus.Subscription
)

// Subjects (ttrpg-api/docs/nats-subjects.md). A pod subscribes to feedSubject while it has a stream
// for the campaign.
func eventSubject(campaignID uuid.UUID) string {
	return fmt.Sprintf("dnd.campaign.%s.table.event_appended", campaignID)
}
func liveSubject(campaignID uuid.UUID) string {
	return fmt.Sprintf("dnd.campaign.%s.table.live_sent", campaignID)
}
func feedSubject(campaignID uuid.UUID) string {
	return fmt.Sprintf("dnd.campaign.%s.table.*", campaignID)
}
