package tabletop

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
)

// the tavern's cellar stairs, down to the crypt
func stairs(players string, finished bool) LinkRecord {
	far := LinkEndRecord{Side: 1, SceneID: crypt, Description: "Up to the tavern"}
	if finished {
		far.X, far.Y = ptr(int32(2)), ptr(int32(3))
	}
	return LinkRecord{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000e1"), Players: players, Ends: []LinkEndRecord{
		{Side: 0, SceneID: tavern, X: ptr(int32(1)), Y: ptr(int32(1)), Description: "Down to the crypt"}, far}}
}

func TestPlayersSeeOnlyTheirEndOfAShownLink(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	seen, ok := player.Link(stairs("shown", true), ptr(tavern))
	if !ok || len(seen.Ends) != 1 || seen.Ends[0].SceneID != tavern {
		t.Fatalf("player sees %+v, %v; want only the tavern's end", seen, ok)
	}
	for _, link := range []LinkRecord{stairs("hidden", true), stairs("shown", false)} {
		if _, ok := player.Link(link, ptr(tavern)); ok {
			t.Errorf("player sees a %s link (finished: %v)", link.Players, link.finished())
		}
	}
	if _, ok := player.Link(stairs("shown", true), nil); ok {
		t.Error("a player on no scene sees a link")
	}
	if all, ok := dm.Link(stairs("hidden", false), ptr(tavern)); !ok || len(all.Ends) != 2 {
		t.Errorf("DM sees %+v, %v; want both ends", all, ok)
	}
}

func TestLinkEventsFollowWhatPlayersSee(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	unfinished, shown, hidden := stairs("shown", false), stairs("shown", true), stairs("hidden", true)
	renamedFar := shown.clone()
	renamedFar.Ends[1].Description = "Back up"
	cases := []struct {
		name, typ string
		payload   linkPayload
		want      string
	}{
		{"unfinished, added", LinkAdded, linkPayload{Link: unfinished}, ""},
		{"finished", LinkUpdated, linkPayload{Link: shown, Before: &unfinished}, LinkAdded},
		{"hidden", LinkUpdated, linkPayload{Link: hidden, Before: &shown}, LinkRemoved},
		{"the far end renamed", LinkUpdated, linkPayload{Link: renamedFar, Before: &shown}, ""},
		{"removed while hidden", LinkRemoved, linkPayload{Link: hidden}, ""},
		{"removed while shown", LinkRemoved, linkPayload{Link: shown}, LinkRemoved},
	}
	for i, c := range cases {
		outs, _ := player.Apply(event(int64(i+1), c.typ, AudienceAll, nil, c.payload))
		got := ""
		if len(outs) == 1 {
			got = outs[0].Type
		}
		if got != c.want {
			t.Errorf("%s: sent %q, want %q", c.name, got, c.want)
		}
		if strings.Contains(sent(t, outs), "Up to the tavern") || strings.Contains(sent(t, outs), crypt.String()) {
			t.Errorf("%s: the far end reached the player: %s", c.name, sent(t, outs))
		}
	}
}
