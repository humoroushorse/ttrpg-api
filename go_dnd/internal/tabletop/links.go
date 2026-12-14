package tabletop

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Scene links (docs/vtt/lld-dnd.md, "Scene links"): one tile to one tile, so a token can go through, on two of the
// campaign's scenes or both on one. DMs make them; what players get is set per link. A link spans two scenes, so its
// events carry no scene: each viewer is sent the ends on the scene they're on (DMs, all of it).

const (
	LinkAdd    = "link.add"
	LinkUpdate = "link.update"
	LinkRemove = "link.remove"

	LinkAdded   = "link.added"
	LinkUpdated = "link.updated"
	LinkRemoved = "link.removed"
)

var linkPlayers = []string{"hidden", "shown", "usable"}

var linkCommandFields = map[string][]string{
	LinkAdd:    {"x", "y", "description", "far_scene_id", "far_description", "players", "through_on_arrival"},
	LinkUpdate: {"link_id", "players", "through_on_arrival", "end", "x", "y", "description"},
	LinkRemove: {"link_id"},
	LinkGo:     {"link_id", "token_id"},
}

// LinkEndRecord is one end of a link (VttSceneLinkEnd). Side 0 is where it was made from; side 1's tile is null
// until the DM clicks it.
type LinkEndRecord struct {
	Side        int16     `json:"side"`
	SceneID     uuid.UUID `json:"scene_id"`
	X           *int32    `json:"x"`
	Y           *int32    `json:"y"`
	Description string    `json:"description"`
}

// LinkRecord is a link as events and the state carry it (VttSceneLink). Players get only its ends on their scene.
type LinkRecord struct {
	ID      uuid.UUID `json:"id"`
	Players string    `json:"players"`
	// a move ending on its tile sends the token through (link_go.go)
	ThroughOnArrival bool            `json:"through_on_arrival"`
	Ends             []LinkEndRecord `json:"ends"`
}

func (l LinkRecord) finished() bool {
	for _, end := range l.Ends {
		if end.X == nil {
			return false
		}
	}
	return len(l.Ends) == 2
}

func (l LinkRecord) clone() LinkRecord {
	out := l
	out.Ends = append([]LinkEndRecord(nil), l.Ends...)
	return out
}

func linkEndRecord(e db.DndVttSceneLinkEnd) LinkEndRecord {
	return LinkEndRecord{Side: e.Side, SceneID: e.SceneID, X: e.X, Y: e.Y, Description: e.Description}
}

// Link is l as v may see it on scene: DMs all of it; players a finished link that isn't hidden, and only its ends on
// that scene (the far scene is the DMs' prep). False when they may not know it's there.
func (v *Viewer) Link(l LinkRecord, scene *uuid.UUID) (LinkRecord, bool) {
	if v.DM() {
		return l, true
	}
	if scene == nil || l.Players == "hidden" || !l.finished() {
		return LinkRecord{}, false
	}
	out := LinkRecord{ID: l.ID, Players: l.Players, ThroughOnArrival: l.ThroughOnArrival}
	for _, end := range l.Ends {
		if end.SceneID == *scene {
			out.Ends = append(out.Ends, end)
		}
	}
	return out, len(out.Ends) > 0
}

type linkPayload struct {
	Link LinkRecord `json:"link"`
	// link.updated: the link before, so players who no longer see it are told it went
	Before *LinkRecord `json:"before,omitempty"`
}

// linkEvent is a link event as v may see it: a player is told of a link when it comes into their view and when it
// leaves it, as they are of an area.
func (v *Viewer) linkEvent(e Event) (string, any, bool) {
	var p linkPayload
	if json.Unmarshal(e.Payload, &p) != nil {
		return "", nil, false
	}
	scene := v.Current()
	gone := map[string]any{"link_id": p.Link.ID}
	if e.Type == LinkRemoved {
		_, was := v.Link(p.Link, scene)
		return LinkRemoved, gone, was
	}
	now, seen := v.Link(p.Link, scene)
	var before LinkRecord
	was := false
	if p.Before != nil {
		before, was = v.Link(*p.Before, scene)
	}
	switch {
	case seen && was && reflect.DeepEqual(now, before):
		// a change they don't see (the far end's description): nothing to send
		return "", nil, false
	case seen && was:
		return LinkUpdated, linkPayload{Link: now}, true
	case seen:
		return LinkAdded, linkPayload{Link: now}, true
	case was:
		return LinkRemoved, gone, true
	}
	return "", nil, false
}

// linkRecords puts ends (ordered by link, then side) together with their links.
func linkRecords(ctx context.Context, q *db.Queries, campaignID uuid.UUID, ends []db.DndVttSceneLinkEnd) ([]LinkRecord, error) {
	var ids []uuid.UUID
	byID := map[uuid.UUID]*LinkRecord{}
	for _, e := range ends {
		if byID[e.LinkID] == nil {
			ids = append(ids, e.LinkID)
			byID[e.LinkID] = &LinkRecord{ID: e.LinkID, Ends: []LinkEndRecord{}}
		}
		byID[e.LinkID].Ends = append(byID[e.LinkID].Ends, linkEndRecord(e))
	}
	if len(ids) == 0 {
		return nil, nil
	}
	links, err := q.SceneLinksByID(ctx, db.SceneLinksByIDParams{CampaignID: campaignID, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		byID[l.ID].Players, byID[l.ID].ThroughOnArrival = l.Players, l.ThroughOnArrival
	}
	out := make([]LinkRecord, 0, len(ids))
	for _, id := range ids {
		// a link row gone meanwhile has no players: left out
		if rec := byID[id]; rec.Players != "" && len(rec.Ends) == 2 {
			out = append(out, *rec)
		}
	}
	return out, nil
}

// linksTouching are the links with an end on any of these scenes, while neither end's scene is in the trash.
func linksTouching(ctx context.Context, q *db.Queries, campaignID uuid.UUID, sceneIDs []uuid.UUID) ([]LinkRecord, error) {
	ends, err := q.SceneLinkEnds(ctx, db.SceneLinkEndsParams{CampaignID: campaignID, SceneIds: sceneIDs})
	if err != nil {
		return nil, err
	}
	return linkRecords(ctx, q, campaignID, ends)
}

// sceneLinks is the scene's links as viewer may see them, for its state.
func sceneLinks(ctx context.Context, q *db.Queries, viewer *Viewer, campaignID, sceneID uuid.UUID) ([]LinkRecord, error) {
	links, err := linksTouching(ctx, q, campaignID, []uuid.UUID{sceneID})
	if err != nil {
		return nil, err
	}
	out := []LinkRecord{}
	for _, l := range links {
		if seen, ok := viewer.Link(l, &sceneID); ok {
			out = append(out, seen)
		}
	}
	return out, nil
}

// linksEvents logs typ (link.removed or link.added) for each link touching the scenes: trashing scenes hides their
// links from everyone, restoring them brings them back. Call it for a trash before the scenes go, and for a restore
// after they're back.
func linksEvents(ctx context.Context, q *db.Queries, campaignID, by uuid.UUID, sceneIDs []uuid.UUID, typ string) ([]Event, error) {
	links, err := linksTouching(ctx, q, campaignID, sceneIDs)
	if err != nil {
		return nil, err
	}
	events := make([]Event, 0, len(links))
	for _, l := range links {
		e, err := appendEvent(ctx, q, campaignID, by, nil, draft{typ: typ, audience: AudienceAll, payload: linkPayload{Link: l}})
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, nil
}

// linksFit refuses a scene's resize that would leave a link's end off it, naming them, so the DM moves or deletes
// them first.
func linksFit(ctx context.Context, q *db.Queries, scene db.DndVttScene, width, height int32) error {
	if width >= scene.WidthCells && height >= scene.HeightCells {
		return nil
	}
	off, err := q.LinkEndsOffScene(ctx, db.LinkEndsOffSceneParams{SceneID: scene.ID, CampaignID: scene.CampaignID,
		Width: width, Height: height})
	if err != nil || len(off) == 0 {
		return err
	}
	return httpx.Conflict("the scene links %s would be off the smaller scene: move or delete them first",
		strings.Join(off, ", "))
}

// linkTile reads x and y, a tile on the command's scene.
func (c *command) linkTile() (*int32, *int32, error) {
	var x, y int32
	xGiven, err := c.f.decode("x", &x, false)
	if err != nil {
		return nil, nil, err
	}
	yGiven, err := c.f.decode("y", &y, false)
	if err != nil {
		return nil, nil, err
	}
	if !xGiven || !yGiven {
		return nil, nil, httpx.Unprocessable("x and y: both fields required")
	}
	if x < 0 || y < 0 || x >= c.scene.WidthCells || y >= c.scene.HeightCells {
		return nil, nil, httpx.Unprocessable("x, y: a tile on the scene, which is %d × %d", c.scene.WidthCells, c.scene.HeightCells)
	}
	return &x, &y, nil
}

func (c *command) linkPlayers(value string) (string, error) {
	if _, err := c.f.decode("players", &value, false); err != nil {
		return "", err
	}
	return value, oneOf("players", value, linkPlayers...)
}

func (c *command) linkEvent(typ string, p linkPayload) (Event, error) {
	return appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: typ, audience: AudienceAll, payload: p})
}

// addLink is link.add: its first end at x, y on the command's scene, and its far end on far_scene_id (this one, or
// another of the campaign's) with no tile until the DM clicks one (link.update, end 1).
func (c *command) addLink() (Event, error) {
	if err := c.who.Require(access.ManageScenes); err != nil {
		return Event{}, err
	}
	x, y, err := c.linkTile()
	if err != nil {
		return Event{}, err
	}
	description, _, err := c.f.text("description", 200, false, false)
	if err != nil || description == nil {
		return Event{}, firstErr(err, httpx.Unprocessable("description: field required"))
	}
	farDescription, _, err := c.f.text("far_description", 200, false, false)
	if err != nil || farDescription == nil {
		return Event{}, firstErr(err, httpx.Unprocessable("far_description: field required"))
	}
	var farSceneID uuid.UUID
	if present, err := c.f.decode("far_scene_id", &farSceneID, false); err != nil || !present {
		return Event{}, firstErr(err, httpx.Unprocessable("far_scene_id: field required"))
	}
	if _, err := liveScene(c.ctx, c.q, c.scene.CampaignID, farSceneID); err != nil {
		var nf *httpx.Error
		if errors.As(err, &nf) {
			return Event{}, httpx.Unprocessable("far_scene_id: no such scene in this campaign")
		}
		return Event{}, err
	}
	players, err := c.linkPlayers("shown")
	if err != nil {
		return Event{}, err
	}
	// stairs and doors take whoever walks onto them, unless the DM says otherwise
	onArrival := true
	if _, err := c.f.decode("through_on_arrival", &onArrival, false); err != nil {
		return Event{}, err
	}
	link, err := c.q.AddSceneLink(c.ctx, db.AddSceneLinkParams{CampaignID: c.scene.CampaignID, Players: players,
		ThroughOnArrival: onArrival, By: c.userID})
	if err != nil {
		return Event{}, err
	}
	rec := LinkRecord{ID: link.ID, Players: link.Players, ThroughOnArrival: link.ThroughOnArrival}
	for _, end := range []db.AddSceneLinkEndParams{
		{LinkID: link.ID, Side: 0, CampaignID: link.CampaignID, SceneID: c.scene.ID, X: x, Y: y, Description: *description},
		{LinkID: link.ID, Side: 1, CampaignID: link.CampaignID, SceneID: farSceneID, Description: *farDescription},
	} {
		row, err := c.q.AddSceneLinkEnd(c.ctx, end)
		if err != nil {
			return Event{}, err
		}
		rec.Ends = append(rec.Ends, linkEndRecord(row))
	}
	return c.linkEvent(LinkAdded, linkPayload{Link: rec})
}

// link is a link with an end on this command's scene while neither end's scene is in the trash; anything else is
// a 404.
func (c *command) link() (LinkRecord, error) {
	var id uuid.UUID
	if present, err := c.f.decode("link_id", &id, false); err != nil || !present {
		return LinkRecord{}, firstErr(err, httpx.Unprocessable("link_id: field required"))
	}
	links, err := linksTouching(c.ctx, c.q, c.scene.CampaignID, []uuid.UUID{c.scene.ID})
	if err != nil {
		return LinkRecord{}, err
	}
	for _, l := range links {
		if l.ID == id {
			return l, nil
		}
	}
	return LinkRecord{}, httpx.NotFound("Link %s not found", id)
}

// updateLink is link.update: what players get, and an end's tile (on its own scene: the far end's first click
// finishes the link) or description.
func (c *command) updateLink() (Event, error) {
	if err := c.who.Require(access.ManageScenes); err != nil {
		return Event{}, err
	}
	before, err := c.link()
	if err != nil {
		return Event{}, err
	}
	after := before.clone()
	changed := false
	if c.f.has("players") {
		if after.Players, err = c.linkPlayers(before.Players); err != nil {
			return Event{}, err
		}
		changed = true
	}
	if c.f.has("through_on_arrival") {
		if _, err := c.f.decode("through_on_arrival", &after.ThroughOnArrival, false); err != nil {
			return Event{}, err
		}
		changed = true
	}
	endChange := c.f.has("x") || c.f.has("y") || c.f.has("description")
	if c.f.has("end") != endChange {
		return Event{}, httpx.Unprocessable("end: with x and y, or description, and only then")
	}
	if endChange {
		var side int16
		if _, err := c.f.decode("end", &side, false); err != nil {
			return Event{}, err
		}
		if side != 0 && side != 1 {
			return Event{}, httpx.Unprocessable("end: 0 (where it was made) or 1 (the far end)")
		}
		end := &after.Ends[side]
		if c.f.has("x") || c.f.has("y") {
			if end.SceneID != c.scene.ID {
				return Event{}, httpx.Unprocessable("x, y: that end is on another scene; send this with its scene_id")
			}
			if end.X, end.Y, err = c.linkTile(); err != nil {
				return Event{}, err
			}
		}
		if description, ok, err := c.f.text("description", 200, false, false); err != nil {
			return Event{}, err
		} else if ok {
			end.Description = *description
		}
		row, err := c.q.UpdateSceneLinkEnd(c.ctx, db.UpdateSceneLinkEndParams{LinkID: before.ID, Side: side,
			CampaignID: c.scene.CampaignID, X: end.X, Y: end.Y, Description: end.Description})
		if err != nil {
			return Event{}, err
		}
		*end = linkEndRecord(row)
		changed = true
	}
	if !changed {
		return Event{}, httpx.Unprocessable("nothing to change: players, through_on_arrival, or end with x and y or description")
	}
	// its updated_at and updated_by, whichever part changed
	if _, err := c.q.UpdateSceneLink(c.ctx, db.UpdateSceneLinkParams{ID: before.ID, CampaignID: c.scene.CampaignID,
		Players: after.Players, ThroughOnArrival: after.ThroughOnArrival, By: c.userID}); err != nil {
		return Event{}, err
	}
	return c.linkEvent(LinkUpdated, linkPayload{Link: after, Before: &before})
}

func (c *command) removeLink() (Event, error) {
	if err := c.who.Require(access.ManageScenes); err != nil {
		return Event{}, err
	}
	gone, err := c.link()
	if err != nil {
		return Event{}, err
	}
	if err := c.q.RemoveSceneLink(c.ctx, db.RemoveSceneLinkParams{ID: gone.ID, CampaignID: c.scene.CampaignID}); err != nil {
		return Event{}, err
	}
	return c.linkEvent(LinkRemoved, linkPayload{Link: gone})
}
