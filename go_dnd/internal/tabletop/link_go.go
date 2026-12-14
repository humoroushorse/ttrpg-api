package tabletop

import (
	"math"
	"slices"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Going through a scene link (docs/vtt/lld-dnd.md, "Scene links", slice 2): the same token, under its id, to the
// link's other end, on this scene or another. Across scenes its players there go with it, and it stays in its fight,
// which then spans both. link.go sends it; a link that goes through on arrival sends a token whose move ends on its
// tile.

// LinkGo is link.go: link_id, token_id, on the token's scene.
const LinkGo = "link.go"

// goThroughLink is link.go: the token covers one end's tile and goes to the other.
func (c *command) goThroughLink() ([]Event, error) {
	t, err := c.token()
	if err != nil {
		return nil, err
	}
	l, err := c.link()
	if err != nil {
		return nil, err
	}
	// what players may not know of (hidden, unfinished) isn't there for them
	if _, seen := c.viewer.Link(l, &c.scene.ID); !seen {
		return nil, httpx.NotFound("Link %s not found", l.ID)
	}
	if !l.finished() {
		return nil, httpx.Conflict("the link is unfinished: its far end has no tile yet")
	}
	from, to, ok := endUnder(l, c.scene.ID, t.X, t.Y, t.SizeCells)
	if !ok {
		return nil, httpx.Unprocessable("token_id: the token isn't on one of this link's tiles here")
	}
	if err := c.mayGoThrough(l, t); err != nil {
		return nil, err
	}
	return c.through(t, l, from, to)
}

// mayGoThrough: DMs send any token through any link; players only through one they may use, and only a token they
// may move.
func (c *command) mayGoThrough(l LinkRecord, t db.DndVttSceneToken) error {
	if c.viewer.DM() {
		return nil
	}
	if l.Players != "usable" {
		return httpx.Forbidden("players don't use this link: the DM sends tokens through it")
	}
	return c.who.RequireMoveToken(tokenAccess(t), c.viewer.Editable)
}

// arrived: t has just been moved; when its footprint is on a tile of a link that goes through on arrival, and the
// mover may send it, it goes. Only a move does this, so landing on the far end never sends it back.
func (c *command) arrived(t db.DndVttSceneToken) ([]Event, error) {
	links, err := linksTouching(c.ctx, c.q, c.scene.CampaignID, []uuid.UUID{c.scene.ID})
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if !l.ThroughOnArrival || !l.finished() {
			continue
		}
		if _, seen := c.viewer.Link(l, &c.scene.ID); !seen {
			continue
		}
		from, to, ok := endUnder(l, c.scene.ID, t.X, t.Y, t.SizeCells)
		if !ok || c.mayGoThrough(l, t) != nil {
			continue
		}
		return c.through(t, l, from, to)
	}
	return nil, nil
}

// endUnder is the end on sceneID whose tile a token at x, y covers, and the other end; false when it covers none
// (side 0 first, for a token big enough to cover both).
func endUnder(l LinkRecord, sceneID uuid.UUID, x, y, size float64) (LinkEndRecord, LinkEndRecord, bool) {
	cells := footprint(x, y, size)
	for i, end := range l.Ends {
		if end.SceneID != sceneID || end.X == nil || end.Y == nil || len(l.Ends) != 2 {
			continue
		}
		if slices.Contains(cells, [2]int32{*end.X, *end.Y}) {
			return end, l.Ends[1-i], true
		}
	}
	return LinkEndRecord{}, LinkEndRecord{}, false
}

// landing is where a token of size lands at end: its top-left on the tile, kept inside the scene.
func landing(s db.DndVttScene, end LinkEndRecord, size float64) (float64, float64) {
	place := func(at int32, cells int32) float64 {
		return math.Max(0, math.Min(float64(at), float64(cells)-size))
	}
	return place(*end.X, s.WidthCells), place(*end.Y, s.HeightCells)
}

// through sends the token to the end: a jump on this scene, or across to another. Whoever sees it is told where it
// went (token.went), on the scene it left and the one it reached, so they can follow it.
func (c *command) through(t db.DndVttSceneToken, l LinkRecord, from, to LinkEndRecord) ([]Event, error) {
	if to.SceneID != c.scene.ID {
		return c.across(t, l, from, to)
	}
	x, y := landing(c.scene, to, t.SizeCells)
	moved, err := c.moveTo(t, x, y)
	if err != nil {
		return nil, err
	}
	went, err := c.went(t, l, from, wentEnd{SceneID: to.SceneID, X: x, Y: y, Description: to.Description})
	return append(moved, went), err
}

// went is token.went on this scene: t went through the link from one end to the other.
func (c *command) went(t db.DndVttSceneToken, l LinkRecord, from LinkEndRecord, to wentEnd) (Event, error) {
	at := tokenAccess(t)
	return c.event(draft{typ: TokenWent, audience: tokenAudience(at), payload: wentPayload{TokenID: t.ID,
		LinkID: l.ID, LinkPlayers: l.Players, From: wentEnd{SceneID: from.SceneID, X: float64(*from.X), Y: float64(*from.Y),
			Description: from.Description}, To: to, Sight: sightOf(at)}})
}

// across moves the token to the far scene: its character's token already there goes, its players on this scene go
// with it, and its fight hears that it's elsewhere.
func (c *command) across(t db.DndVttSceneToken, l LinkRecord, from, to LinkEndRecord) ([]Event, error) {
	farScene, err := liveScene(c.ctx, c.q, c.scene.CampaignID, to.SceneID)
	if err != nil {
		return nil, err
	}
	x, y := landing(farScene, to, t.SizeCells)
	arrival := wentEnd{SceneID: farScene.ID, X: x, Y: y, Description: to.Description}
	// first, so its players hear it on this scene before they follow it
	left, err := c.went(t, l, from, arrival)
	if err != nil {
		return nil, err
	}
	far, err := newCommand(c.ctx, c.q, c.who, c.st, farScene, c.userID, c.commandID, fields{}, c.stats)
	if err != nil {
		return nil, err
	}
	before, err := playedTokens(c.ctx, c.q, c.scene.CampaignID)
	if err != nil {
		return nil, err
	}
	number, events, err := far.makeRoom(t)
	if err != nil {
		return nil, err
	}
	events = append([]Event{left}, events...)
	followed, err := c.followers(t, farScene.ID)
	if err != nil {
		return nil, err
	}
	events = append(events, followed...)
	at := tokenAccess(t)
	gone, err := c.event(draft{typ: TokenRemoved, audience: tokenAudience(at),
		payload: removePayload{TokenID: t.ID, Layer: t.Layer, Sight: sightOf(at)}})
	if err != nil {
		return nil, err
	}
	if err := c.q.MoveTokenToScene(c.ctx, db.MoveTokenToSceneParams{ID: t.ID, CampaignID: t.CampaignID,
		SceneID: farScene.ID, X: x, Y: y, Number: number, By: c.userID}); err != nil {
		return nil, err
	}
	rec, err := far.record(t.ID)
	if err != nil {
		return nil, err
	}
	came, err := far.event(draft{typ: TokenAdded, audience: tokenAudience(accessToken(rec)), payload: tokenPayload{Token: rec}})
	if err != nil {
		return nil, err
	}
	moved := t
	moved.SceneID, moved.X, moved.Y = farScene.ID, x, y
	reached, err := far.went(moved, l, from, arrival)
	if err != nil {
		return nil, err
	}
	events = append(events, gone, came, reached)
	entered, err := far.trapsEntered(t.ID, nil, x, y, t.SizeCells)
	if err != nil {
		return nil, err
	}
	fought, err := c.fightHears(rec)
	if err != nil {
		return nil, err
	}
	away, err := awayChanged(c.ctx, c.q, c.who, c.st, c.userID, before, c.stats)
	if err != nil {
		return nil, err
	}
	return append(append(append(events, entered...), fought...), away...), nil
}

// makeRoom, on the far scene, for t: its character's token there goes (one a scene), and t's number when this scene
// has it already becomes this scene's next. The number t keeps, or takes.
func (c *command) makeRoom(t db.DndVttSceneToken) (*int32, []Event, error) {
	rows, err := c.q.SceneTokens(c.ctx, c.scene.ID)
	if err != nil {
		return nil, nil, err
	}
	var events []Event
	numberTaken := false
	for _, row := range rows {
		if t.CharacterID != nil && row.CharacterID != nil && *row.CharacterID == *t.CharacterID {
			old, err := c.tokenByIDAnySight(row.ID)
			if err != nil {
				return nil, nil, err
			}
			gone, err := c.removeToken(old)
			if err != nil {
				return nil, nil, err
			}
			events = append(events, gone...)
			continue
		}
		if t.Number != nil && row.Number != nil && *row.Number == *t.Number {
			numberTaken = true
		}
	}
	if !numberTaken {
		return t.Number, events, nil
	}
	next, err := c.q.NextTokenNumber(c.ctx, db.NextTokenNumberParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
	return &next, events, err
}

// tokenByIDAnySight is a token on this command's scene, whoever may see it: one going because another arrived.
func (c *command) tokenByIDAnySight(tokenID uuid.UUID) (db.DndVttSceneToken, error) {
	t, err := c.q.Token(c.ctx, db.TokenParams{ID: tokenID, CampaignID: c.scene.CampaignID})
	if err == nil && t.SceneID != c.scene.ID {
		return db.DndVttSceneToken{}, httpx.NotFound("Token %s not found", tokenID)
	}
	return t, err
}

// followers moves t's character's players on this scene to the far one (back with everyone when it's the active
// scene). A marker, a summon too, moves nobody.
func (c *command) followers(t db.DndVttSceneToken, farSceneID uuid.UUID) ([]Event, error) {
	if t.Kind != "character" || t.CharacterID == nil {
		return nil, nil
	}
	players, err := c.q.CharacterPlayersOn(c.ctx, db.CharacterPlayersOnParams{CampaignID: c.scene.CampaignID,
		CharacterID: *t.CharacterID, SceneID: c.scene.ID})
	if err != nil {
		return nil, err
	}
	var sceneID *uuid.UUID
	if c.st.ActiveSceneID == nil || *c.st.ActiveSceneID != farSceneID {
		sceneID = &farSceneID
	}
	arriving := farSceneID
	var events []Event
	for _, playerID := range players {
		moved, err := moveMember(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, playerID, sceneID, &arriving)
		if err != nil {
			return nil, err
		}
		events = append(events, moved...)
	}
	return events, nil
}

// fightHears: a token in a fight stays in it wherever it goes; the fight's scene is told where it is now (elsewhere,
// or back). Nothing when it isn't in one.
func (c *command) fightHears(rec TokenRecord) ([]Event, error) {
	rows, err := c.q.TokenCombatants(c.ctx, []uuid.UUID{rec.ID})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	cb, err := c.q.TokenCombatant(c.ctx, rec.ID)
	if err != nil {
		return nil, err
	}
	sceneID := rows[0].SceneID
	e, err := appendEvent(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, draft{typ: EncounterUpdated,
		audience: AudienceAll, sceneID: &sceneID,
		payload: encounterUpdatedPayload{EncounterID: cb.EncounterID, Combatants: []CombatantRecord{combatantRecord(cb, rec)}}})
	return []Event{e}, err
}
