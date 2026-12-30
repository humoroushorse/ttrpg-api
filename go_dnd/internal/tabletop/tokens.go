package tabletop

import (
	"slices"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

const (
	TokenMove   = "token.move"
	TokenAdd    = "token.add"
	TokenUpdate = "token.update"
	TokenRemove = "token.remove"
	// every character of the campaign without a token on the scene gets one in its arrival zone (DMs)
	PartyPlace = "party.place"
)

// What players may set on a token they place themselves (TableSettings): their character's spot, or a
// summon's name, look and size. The rest (disposition, numbers, what players see, the DM layer) stays
// the DMs'.
var playerAddFields = map[string][]string{
	"character": {"kind", "character_id", "x", "y"},
	"marker":    {"kind", "controller_character_id", "name", "image_url", "size_cells", "x", "y"},
}

var dispositions = []string{"party", "friendly", "neutral", "hostile"}

// position reads x and y, and checks the token fits on the scene there.
func (c *command) position(size float64, required bool, x, y *float64) error {
	for _, axis := range []struct {
		key string
		dst *float64
	}{{"x", x}, {"y", y}} {
		present, err := c.f.decode(axis.key, axis.dst, false)
		if err != nil {
			return err
		}
		if !present && required {
			return httpx.Unprocessable("%s: field required", axis.key)
		}
	}
	return fits(c.scene, *x, *y, size)
}

// fits: a token's whole footprint is on the scene.
func fits(s db.DndVttScene, x, y, size float64) error {
	if size > float64(s.WidthCells) || size > float64(s.HeightCells) {
		return httpx.Unprocessable("size_cells: the token is bigger than the scene")
	}
	if err := finite("x", x, 0, float64(s.WidthCells)-size); err != nil {
		return err
	}
	return finite("y", y, 0, float64(s.HeightCells)-size)
}

func (c *command) move() ([]Event, error) {
	t, err := c.token()
	if err != nil {
		return nil, err
	}
	at := tokenAccess(t)
	if err := c.who.RequireMoveToken(at, c.viewer.Editable); err != nil {
		return nil, err
	}
	x, y := t.X, t.Y
	if err := c.position(t.SizeCells, true, &x, &y); err != nil {
		return nil, err
	}
	path, err := readPath(c.f)
	if err != nil {
		return nil, err
	}
	if err := c.readRequestID(); err != nil {
		return nil, err
	}
	cost, err := c.moveCost(t, x, y, path)
	if err != nil {
		return nil, err
	}
	if err := c.allowMove(cost); err != nil {
		return nil, err
	}
	moved, err := c.moveTo(t, x, y)
	if err != nil {
		return nil, err
	}
	spent, err := c.spendMove(t, x, y, cost)
	if err != nil {
		return nil, err
	}
	t.X, t.Y = x, y
	through, err := c.arrived(t)
	return append(append(moved, spent...), through...), err
}

// readRequestID reads token.move's request_id: a DM allowing a player's move.request by making it.
func (c *command) readRequestID() error {
	if !c.f.has("request_id") {
		return nil
	}
	if err := c.who.Require(access.RunFights); err != nil {
		return err
	}
	var id uuid.UUID
	if _, err := c.f.decode("request_id", &id, false); err != nil {
		return err
	}
	c.requestID = &id
	return nil
}

// moveTo puts a token at x, y on this scene: the hidden traps it enters, the areas following it, its token.moved.
func (c *command) moveTo(t db.DndVttSceneToken, x, y float64) ([]Event, error) {
	if err := c.q.MoveToken(c.ctx, db.MoveTokenParams{ID: t.ID, CampaignID: t.CampaignID, X: x, Y: y, By: c.userID}); err != nil {
		return nil, err
	}
	// first: the answer's seq is the move's, which the mover's stream gets (a trap's notice is the DMs')
	entered, err := c.trapsEntered(t.ID, &[3]float64{t.X, t.Y, t.SizeCells}, x, y, t.SizeCells)
	if err != nil {
		return nil, err
	}
	followed, err := c.followCaster(t.ID, t.X, t.Y, x, y)
	if err != nil {
		return nil, err
	}
	entered = append(entered, followed...)
	at := tokenAccess(t)
	e, err := c.event(draft{typ: TokenMoved, audience: tokenAudience(at),
		payload: movePayload{TokenID: t.ID, X: x, Y: y, RequestID: c.requestID, Sight: sightOf(at)}})
	return append(entered, e), err
}

// tokenFields are the fields token.add and token.update share, applied to base.
type tokenFields struct {
	db.UpdateTokenParams
	kind        string
	characterID *uuid.UUID
}

func (c *command) tokenFields(base tokenFields, create bool) (tokenFields, map[string]bool, error) {
	f, in := c.f, base
	present := map[string]bool{}
	mark := func(key string, ok bool) { present[key] = ok }
	var err error
	var ok bool

	if ok, err = f.decode("controller_character_id", &in.ControllerCharacterID, true); err != nil {
		return in, nil, err
	}
	mark("controller_character_id", ok)
	if name, ok, err := f.text("name", 200, true, false); err != nil {
		return in, nil, err
	} else if ok {
		in.Name = name
		mark("name", true)
	}
	if playerName, ok, err := f.text("player_name", 200, true, true); err != nil {
		return in, nil, err
	} else if ok {
		in.PlayerName = playerName
		mark("player_name", true)
	}
	if ok, err = f.decode("number", &in.Number, true); err != nil {
		return in, nil, err
	}
	mark("number", ok)
	if in.Number != nil && *in.Number < 1 {
		return in, nil, httpx.Unprocessable("number must be 1 or more")
	}
	if ok, err = f.decode("disposition", &in.Disposition, false); err != nil {
		return in, nil, err
	}
	mark("disposition", ok)
	if in.Disposition != "" {
		if err := oneOf("disposition", in.Disposition, dispositions...); err != nil {
			return in, nil, err
		}
	}
	if _, err = f.decode("player_disposition", &in.PlayerDisposition, true); err != nil {
		return in, nil, err
	}
	if in.PlayerDisposition != nil {
		if err := oneOf("player_disposition", *in.PlayerDisposition, dispositions...); err != nil {
			return in, nil, err
		}
	}
	if image, ok, err := f.text("image_url", 2048, true, false); err != nil {
		return in, nil, err
	} else if ok {
		in.ImageUrl = image
	}
	if in.ImageUrl != nil {
		if err := imageURL("image_url", *in.ImageUrl); err != nil {
			return in, nil, err
		}
	}
	if _, err = f.decode("size_cells", &in.SizeCells, false); err != nil {
		return in, nil, err
	}
	if err := finite("size_cells", in.SizeCells, 0.25, 50); err != nil {
		return in, nil, err
	}
	if _, err = f.decode("layer", &in.Layer, false); err != nil {
		return in, nil, err
	}
	if err := oneOf("layer", in.Layer, access.LayerTokens, access.LayerDM); err != nil {
		return in, nil, err
	}
	if in.ControllerCharacterID != nil {
		if in.kind == "character" {
			return in, nil, httpx.Unprocessable("controller_character_id: only a marker has one (a character token is moved by whoever can edit the character)")
		}
		if !c.viewer.Known[*in.ControllerCharacterID] {
			return in, nil, httpx.Unprocessable("controller_character_id: not a character in this campaign")
		}
	}
	if in.kind == "marker" && in.Name == nil {
		return in, nil, httpx.Unprocessable("name: a marker needs one")
	}
	return in, present, nil
}

func (c *command) add() ([]Event, error) {
	in := tokenFields{UpdateTokenParams: db.UpdateTokenParams{SizeCells: 1, Layer: access.LayerTokens}}
	if present, err := c.f.decode("kind", &in.kind, false); err != nil || !present {
		return nil, firstErr(err, httpx.Unprocessable("kind: field required"))
	}
	if err := oneOf("kind", in.kind, "character", "marker"); err != nil {
		return nil, err
	}
	if _, err := c.f.decode("character_id", &in.characterID, true); err != nil {
		return nil, err
	}
	dm := c.who.Can(access.PlaceTokens)
	if !dm {
		if err := c.playerAdd(in); err != nil {
			return nil, err
		}
	}
	switch {
	case in.kind == "character" && in.characterID == nil:
		return nil, httpx.Unprocessable("character_id: field required for a character token")
	case in.kind == "character" && !c.viewer.Known[*in.characterID]:
		return nil, httpx.Unprocessable("character_id: not a character in this campaign")
	case in.kind == "marker" && in.characterID != nil:
		return nil, httpx.Unprocessable("character_id: a marker isn't a character (give a copy its own marker)")
	}
	in, present, err := c.tokenFields(in, true)
	if err != nil {
		return nil, err
	}
	if !present["disposition"] {
		in.Disposition = "neutral"
		// a player's summon is on the party's side, and never numbered as a hostile
		if in.kind == "character" || !dm {
			in.Disposition = "party"
		}
	}
	hiddenByDefault := in.kind == "marker" && in.Disposition == "hostile"
	if hiddenByDefault && !present["player_name"] && parseSettings(c.scene.Settings).TokenReveal == "numbers" {
		empty := "" // players see only the number
		in.PlayerName = &empty
	}
	if hiddenByDefault && !present["number"] {
		n, err := c.q.NextTokenNumber(c.ctx, db.NextTokenNumberParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID})
		if err != nil {
			return nil, err
		}
		in.Number = &n
	}
	var x, y float64
	if err := c.position(in.SizeCells, true, &x, &y); err != nil {
		return nil, err
	}
	if !dm {
		if err := c.playerSpot(in, x, y); err != nil {
			return nil, err
		}
	}
	row, err := c.q.AddToken(c.ctx, db.AddTokenParams{CampaignID: c.scene.CampaignID, SceneID: c.scene.ID, Kind: in.kind,
		CharacterID: in.characterID, ControllerCharacterID: in.ControllerCharacterID, Name: in.Name,
		PlayerName: in.PlayerName, Number: in.Number, Disposition: in.Disposition, PlayerDisposition: in.PlayerDisposition,
		ImageUrl: in.ImageUrl, X: x, Y: y, SizeCells: in.SizeCells, Layer: in.Layer, By: c.userID})
	if err != nil {
		return nil, err
	}
	rec, err := c.record(row.ID)
	if err != nil {
		return nil, err
	}
	if view, ok := c.viewer.Token(rec); ok {
		c.answer = &view
	}
	e, err := c.event(draft{typ: TokenAdded, audience: tokenAudience(accessToken(rec)), payload: tokenPayload{Token: rec}})
	if err != nil {
		return nil, err
	}
	entered, err := c.trapsEntered(rec.ID, nil, x, y, in.SizeCells)
	return append([]Event{e}, entered...), err
}

func (c *command) update() ([]Event, error) {
	if err := c.who.Require(access.PlaceTokens); err != nil {
		return nil, err
	}
	t, err := c.token()
	if err != nil {
		return nil, err
	}
	base := tokenFields{kind: t.Kind, characterID: t.CharacterID, UpdateTokenParams: db.UpdateTokenParams{
		ControllerCharacterID: t.ControllerCharacterID, Name: t.Name, PlayerName: t.PlayerName, Number: t.Number,
		Disposition: t.Disposition, PlayerDisposition: t.PlayerDisposition, ImageUrl: t.ImageUrl,
		SizeCells: t.SizeCells, Layer: t.Layer, SeenBy: t.SeenBy}}
	in, _, err := c.tokenFields(base, false)
	if err != nil {
		return nil, err
	}
	if _, err := c.f.decode("seen_by", &in.SeenBy, false); err != nil {
		return nil, err
	}
	if err := oneOf("seen_by", in.SeenBy, access.SeenByEveryone, access.SeenByPlayersOfIt); err != nil {
		return nil, err
	}
	if err := fits(c.scene, t.X, t.Y, in.SizeCells); err != nil {
		return nil, err
	}
	before := tokenAccess(t)
	var was TokenRecord
	if in.Layer != t.Layer || in.SeenBy != t.SeenBy {
		if was, err = c.record(t.ID); err != nil {
			return nil, err
		}
	}
	in.ID, in.CampaignID, in.By = t.ID, t.CampaignID, c.userID
	if _, err := c.q.UpdateToken(c.ctx, in.UpdateTokenParams); err != nil {
		return nil, err
	}
	rec, err := c.record(t.ID)
	if err != nil {
		return nil, err
	}
	if view, ok := c.viewer.Token(rec); ok {
		c.answer = &view
	}
	p := tokenPayload{Token: rec}
	if t.Layer != rec.Layer {
		p.PreviousLayer = t.Layer
	}
	if t.SeenBy != rec.SeenBy {
		p.PreviousSeenBy = t.SeenBy
	}
	e, err := c.event(draft{typ: TokenUpdated, audience: tokenAudience(before, accessToken(rec)), payload: p})
	// in a fight, players who knew it keep what they last saw, or come to know it
	if err != nil || before.HiddenFromPlayers() == accessToken(rec).HiddenFromPlayers() {
		return []Event{e}, err
	}
	fought, err := c.tokenLayerChanged(was, rec)
	if err != nil || fought == nil {
		return []Event{e}, err
	}
	return []Event{e, *fought}, nil
}

func (c *command) remove() ([]Event, error) {
	t, err := c.token()
	if err != nil {
		return nil, err
	}
	if !c.who.Can(access.PlaceTokens) {
		var err error
		switch {
		case t.Kind == "marker":
			err = c.who.RequireSummon(t.ControllerCharacterID, c.viewer.Editable, c.table.placement())
		case t.Kind == "character" && t.CharacterID != nil:
			err = c.who.RequirePlaceCharacter(*t.CharacterID, c.viewer.Editable, c.table.placement())
			if err == nil {
				err = c.notFighting(t)
			}
		default:
			err = c.who.Require(access.PlaceTokens)
		}
		if err != nil {
			return nil, err
		}
	}
	return c.removeToken(t)
}

// notFighting refuses a player's removal of a token in a fight: placing it again wouldn't put it back in.
func (c *command) notFighting(t db.DndVttSceneToken) error {
	rows, err := c.q.TokenCombatants(c.ctx, []uuid.UUID{t.ID})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	name := "This character"
	if t.Name != nil && *t.Name != "" {
		name = *t.Name
	}
	return httpx.Conflict("%s is in the fight: ask the DM", name)
}

// removeToken takes a token off this scene, and out of its fight.
func (c *command) removeToken(t db.DndVttSceneToken) ([]Event, error) {
	// the foreign key takes its combatant; players who knew it hidden aren't told the token went
	fought, err := tokenLeavingFight(c.ctx, c.q, c.scene.CampaignID, c.userID, c.commandID, []uuid.UUID{t.ID})
	if err != nil {
		return nil, err
	}
	if err := c.q.RemoveToken(c.ctx, db.RemoveTokenParams{ID: t.ID, CampaignID: t.CampaignID}); err != nil {
		return nil, err
	}
	at := tokenAccess(t)
	e, err := c.event(draft{typ: TokenRemoved, audience: tokenAudience(at),
		payload: removePayload{TokenID: t.ID, Layer: t.Layer, Sight: sightOf(at)}})
	// in seq order, or streams see a gap
	return append(fought, e), err
}

// playerAdd checks a player's token.add before anything is read from it: what the table lets them
// place, and only the fields a player may set.
func (c *command) playerAdd(in tokenFields) error {
	allowed := playerAddFields[in.kind]
	for key := range c.f {
		if key != "type" && key != "command_id" && key != "scene_id" && !slices.Contains(allowed, key) {
			return httpx.Forbidden("only the campaign's DMs can set %s", key)
		}
	}
	p := c.table.placement()
	if in.kind == "character" {
		if in.characterID == nil {
			return httpx.Unprocessable("character_id: field required for a character token")
		}
		return c.who.RequirePlaceCharacter(*in.characterID, c.viewer.Editable, p)
	}
	var controller *uuid.UUID
	if _, err := c.f.decode("controller_character_id", &controller, true); err != nil {
		return err
	}
	return c.who.RequireSummon(controller, c.viewer.Editable, p)
}

// playerSpot checks where a player puts a token: their character in the scene's arrival zone when it has
// one; a summon anywhere, up to the table's cap per character.
func (c *command) playerSpot(in tokenFields, x, y float64) error {
	if in.kind == "character" {
		zone, err := arrivalZone(c.ctx, c.q, c.scene)
		if err != nil {
			return err
		}
		inside := zone == nil
		if !inside {
			inside = true
			for _, cell := range footprint(x, y, in.SizeCells) {
				inside = inside && covers(zone, [][2]int32{cell})
			}
		}
		if !inside {
			return httpx.Unprocessable("place your character in the scene's arrival zone")
		}
		return nil
	}
	n, err := c.q.CountSummons(c.ctx, db.CountSummonsParams{SceneID: c.scene.ID, CampaignID: c.scene.CampaignID,
		CharacterID: *in.ControllerCharacterID})
	if err != nil {
		return err
	}
	if int(n) >= c.table.SummonsPerCharacter {
		return httpx.Conflict("that character already has %d summons on this scene, the table's most", n)
	}
	return nil
}

// placeParty is party.place: every live character of the campaign without a token on the scene gets one,
// nearest the middle of its arrival zone (DMs).
func (c *command) placeParty() ([]Event, error) {
	if err := c.who.Require(access.PlaceTokens); err != nil {
		return nil, err
	}
	party := make([]uuid.UUID, 0, len(c.viewer.Known))
	for id := range c.viewer.Known {
		party = append(party, id)
	}
	return placeCharacters(c.ctx, c.q, c.scene, party, c.userID, c.commandID)
}
