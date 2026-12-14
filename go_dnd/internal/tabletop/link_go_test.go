package tabletop

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// cryptStairs from the tavern's (1, 1) to the crypt's (4, 5)
var cryptStairs = LinkRecord{ID: uuid.New(), Players: "usable", Ends: []LinkEndRecord{
	{Side: 0, SceneID: tavern, X: ptr(int32(1)), Y: ptr(int32(1)), Description: "Down"},
	{Side: 1, SceneID: crypt, X: ptr(int32(4)), Y: ptr(int32(5)), Description: "Up"},
}}

func TestATokenGoesFromTheEndItCovers(t *testing.T) {
	from, to, ok := endUnder(cryptStairs, tavern, 1, 1, 1)
	if !ok || from.Side != 0 || to.SceneID != crypt {
		t.Errorf("a Medium token on the tavern's tile goes to the crypt: %v %+v %+v", ok, from, to)
	}
	// a Large token whose footprint takes in the tile, its top-left a cell up and left
	if _, _, ok := endUnder(cryptStairs, tavern, 0, 0, 2); !ok {
		t.Error("a Large token covering the tile is on it")
	}
	if _, _, ok := endUnder(cryptStairs, tavern, 2, 1, 1); ok {
		t.Error("a token beside the tile isn't on it")
	}
	if _, _, ok := endUnder(cryptStairs, crypt, 1, 1, 1); ok {
		t.Error("the tavern's tile isn't on the crypt")
	}
	if from, to, ok := endUnder(cryptStairs, crypt, 4, 5, 1); !ok || from.Side != 1 || to.SceneID != tavern {
		t.Errorf("from the far end it goes back: %v %+v %+v", ok, from, to)
	}
	unfinished := LinkRecord{Ends: []LinkEndRecord{cryptStairs.Ends[0], {Side: 1, SceneID: crypt}}}
	if _, _, ok := endUnder(unfinished, crypt, 0, 0, 1); ok {
		t.Error("an end with no tile has nothing to be on")
	}
}

func TestATokenLandsInsideTheScene(t *testing.T) {
	crypt := db.DndVttScene{WidthCells: 6, HeightCells: 6}
	corner := LinkEndRecord{X: ptr(int32(5)), Y: ptr(int32(5))}
	if x, y := landing(crypt, corner, 1); x != 5 || y != 5 {
		t.Errorf("a Medium token lands on the tile: %v, %v", x, y)
	}
	if x, y := landing(crypt, corner, 2); x != 4 || y != 4 {
		t.Errorf("a Large one is pulled back inside the scene: %v, %v", x, y)
	}
	if x, y := landing(crypt, corner, 0.5); x != 5 || y != 5 {
		t.Errorf("a Tiny one lands on the tile: %v, %v", x, y)
	}
}

func TestACombatantElsewhere(t *testing.T) {
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	gone := CombatantRecord{ID: uuid.New(), TokenID: spawn.ID, Layer: access.LayerTokens, Kind: "marker",
		Face: &CombatantLook{Name: "#3"}, TokenSceneID: crypt}
	view, ok := dm.Combatant(gone, tavern)
	if !ok || !view.Elsewhere || view.TokenSceneID == nil || *view.TokenSceneID != crypt || view.Face == nil {
		t.Errorf("DMs see it's on the crypt, with its face: %+v", view)
	}
	view, ok = player.Combatant(gone, tavern)
	if !ok || !view.Elsewhere || view.TokenSceneID != nil {
		t.Errorf("players see it's elsewhere, not where: %+v", view)
	}
	here := gone
	here.TokenSceneID = tavern
	if view, _ := dm.Combatant(here, tavern); view.Elsewhere || view.Face != nil {
		t.Errorf("one on the fight's scene isn't elsewhere: %+v", view)
	}
	before := gone
	before.TokenSceneID = uuid.Nil
	if view, _ := dm.Combatant(before, tavern); view.Elsewhere {
		t.Error("a record from before fights spanned scenes isn't elsewhere")
	}
}

func TestWentNamesOnlyTheEndOnTheirScene(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	tok := uuid.New()
	went := func(players string) Event {
		return event(1, TokenWent, AudienceAll, ptr(tavern), wentPayload{TokenID: tok, LinkPlayers: players,
			From: wentEnd{SceneID: tavern, X: 2, Y: 2, Description: "Down to the crypt"},
			To:   wentEnd{SceneID: crypt, X: 5, Y: 5, Description: "Up to the tavern"}})
	}
	got := sent(t, mustApply(t, player, went("usable")))
	if !strings.Contains(got, "Down to the crypt") || strings.Contains(got, "Up to the tavern") || strings.Contains(got, "link_players") {
		t.Errorf("a player on the tavern reads the tavern's end only: %s", got)
	}
	if got := sent(t, mustApply(t, player, went("hidden"))); strings.Contains(got, "crypt") {
		t.Errorf("nothing of a hidden link: %s", got)
	}
	if got := sent(t, mustApply(t, dm, went("hidden"))); !strings.Contains(got, "Up to the tavern") {
		t.Errorf("the DMs read both ends: %s", got)
	}
}
