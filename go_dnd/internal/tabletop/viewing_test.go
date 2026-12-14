package tabletop

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
)

// a DM viewing the crypt as the player, who is really in the tavern
func viewOfCrypt() *Viewer {
	v := viewerFor(playerID, access.Player, ptr(tavern), nil)
	v.Pinned, v.ViewedBy = ptr(crypt), ownerID
	return v
}

func TestPlayerViewStaysOnTheDMsScene(t *testing.T) {
	view := viewOfCrypt()
	inCrypt := event(1, TokenMoved, AudienceAll, ptr(crypt), movePayload{TokenID: spawn.ID, X: 1, Y: 1})
	if outs, _ := view.Apply(inCrypt); len(outs) != 1 {
		t.Error("the view gets the crypt's events, the scene the DM has open")
	}
	inTavern := event(2, TokenMoved, AudienceAll, ptr(tavern), movePayload{TokenID: spawn.ID, X: 1, Y: 1})
	if outs, _ := view.Apply(inTavern); len(outs) != 0 {
		t.Error("the view got the tavern's event, where the player really is")
	}
	// the player is moved, then everyone: the view stays, telling the tab to load it again
	moved := event(3, MemberMoved, AudienceDMs, nil, memberMovedPayload{UserID: playerID, SceneID: ptr(tavern)})
	outs, _ := view.Apply(moved)
	if len(outs) != 1 || !strings.Contains(sent(t, outs), crypt.String()) || *view.Current() != crypt {
		t.Errorf("member.moved should name the view's scene and leave it there: %s, now %v", sent(t, outs), view.Current())
	}
	activated := event(4, SceneActivated, AudienceAll, nil, activatedPayload{SceneID: ptr(tavern)})
	outs, _ = view.Apply(activated)
	if len(outs) != 1 || !strings.Contains(sent(t, outs), crypt.String()) || *view.Current() != crypt {
		t.Errorf("scene.activated should name the view's scene and leave it there: %s, now %v", sent(t, outs), view.Current())
	}
	if view.Active == nil || *view.Active != tavern || view.Moved != nil {
		t.Errorf("the view still follows where the player really is: active %v, moved %v", view.Active, view.Moved)
	}
}

func TestPlayerViewSeesWhatThePlayerWould(t *testing.T) {
	view := viewOfCrypt()
	hooded := spawn
	hooded.SceneID = crypt
	ambush := hooded
	ambush.ID, ambush.Layer = uuid.New(), access.LayerDM
	for _, e := range []Event{
		event(1, TokenAdded, AudienceAll, ptr(crypt), tokenPayload{Token: hooded}),
		event(2, TokenAdded, AudienceAll, ptr(crypt), tokenPayload{Token: ambush}),
	} {
		outs, _ := view.Apply(e)
		got := sent(t, outs)
		for _, secret := range []string{"Vampire Spawn", "hostile", "player_name", ambush.ID.String()} {
			if strings.Contains(got, secret) {
				t.Errorf("the view of %s holds %q: %s", e.Type, secret, got)
			}
		}
	}
}

func TestPlayerViewShowsNoCurtain(t *testing.T) {
	view := viewOfCrypt()
	down := event(1, CurtainChanged, AudienceDMs, nil, CurtainView{Down: true})
	if _, action := view.Apply(down); action != ReloadForCurtain {
		t.Errorf("the curtain coming down for the player should reload the view (its banner says so), got %v", action)
	}
	// the view built again, the curtain down for the player
	view = viewOfCrypt()
	view.Curtain = true
	if view.Curtained() {
		t.Error("a player view is never behind the curtain")
	}
	hooded := spawn
	hooded.SceneID = crypt
	if outs, _ := view.Apply(event(2, TokenAdded, AudienceAll, ptr(crypt), tokenPayload{Token: hooded})); len(outs) != 1 {
		t.Error("the view should show the scene with the curtain down")
	}
	again := event(3, CurtainChanged, AudienceDMs, nil, CurtainView{Down: true})
	if _, action := view.Apply(again); action != Continue {
		t.Errorf("a curtain change that leaves the player where they were changes nothing, got %v", action)
	}
}

func TestViewAsAsks(t *testing.T) {
	dm := access.CampaignFrom(campaignID, ownerID, ownerID, nil, nil)
	player := access.CampaignFrom(campaignID, playerID, ownerID, ptr(string(access.Player)), nil)
	status := func(err error) int {
		var e *httpx.Error
		if errors.As(err, &e) {
			return e.Status
		}
		return 0
	}
	if view, err := viewAs(context.Background(), nil, dm, ownerID, nil); view != nil || err != nil {
		t.Errorf("no view_as, no view: %v %v", view, err)
	}
	if _, err := viewAs(context.Background(), nil, player, playerID, ptr(viewAsNewPlayer)); status(err) != http.StatusForbidden {
		t.Errorf("a player viewing as another should be a 403, got %v", err)
	}
	if _, err := viewAs(context.Background(), nil, dm, ownerID, ptr("not-an-id")); status(err) != http.StatusUnprocessableEntity {
		t.Errorf("view_as that isn't an id or new should be a 422, got %v", err)
	}
	first, err := viewAs(context.Background(), nil, dm, ownerID, ptr(viewAsNewPlayer))
	second, _ := viewAs(context.Background(), nil, dm, ownerID, ptr(viewAsNewPlayer))
	if err != nil || first.Campaign.Role != access.Player || first.Campaign.Owner {
		t.Fatalf("a new player is a player who owns nothing: %+v %v", first, err)
	}
	if first.UserID == uuid.Nil || first.UserID == second.UserID {
		t.Errorf("a new player's id matches no one, the nil id (every one) least of all: %v %v", first.UserID, second.UserID)
	}
}

func TestPlayerViewEndsWithItsDM(t *testing.T) {
	demoted := event(1, MemberUpdated, AudienceAll, nil, memberPayload{UserID: ownerID, Role: string(access.Player)})
	if _, action := viewOfCrypt().Apply(demoted); action != ReloadAndClose {
		t.Errorf("a view's stream should end when its DM is made a player, got %v", action)
	}
	left := event(2, MemberLeft, AudienceAll, nil, memberPayload{UserID: ownerID})
	if _, action := viewOfCrypt().Apply(left); action != Close {
		t.Errorf("a view's stream should end when its DM leaves, got %v", action)
	}
	other := event(3, MemberUpdated, AudienceAll, nil, memberPayload{UserID: otherID, Role: string(access.DM)})
	if _, action := viewOfCrypt().Apply(other); action != Continue {
		t.Errorf("someone else's role changing leaves the view, got %v", action)
	}
}
