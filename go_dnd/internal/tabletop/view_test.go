package tabletop

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

var (
	campaignID = uuid.MustParse("00000000-0000-0000-0000-0000000000c1")
	ownerID    = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	playerID   = uuid.MustParse("00000000-0000-0000-0000-00000000000c")
	otherID    = uuid.MustParse("00000000-0000-0000-0000-00000000000d")
	ezmerelda  = uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	ireena     = uuid.MustParse("00000000-0000-0000-0000-0000000000a2")
	tavern     = uuid.MustParse("00000000-0000-0000-0000-0000000000b1")
	crypt      = uuid.MustParse("00000000-0000-0000-0000-0000000000b2")
)

func ptr[T any](v T) *T { return &v }

func viewerFor(user uuid.UUID, role access.Role, active, moved *uuid.UUID) *Viewer {
	var r *string
	if role != access.None {
		r = ptr(string(role))
	}
	who := access.CampaignFrom(campaignID, user, ownerID, r, nil)
	characters := []db.CampaignCharacterEditorsRow{{CharacterID: ezmerelda, OwnerID: playerID}, {CharacterID: ireena, OwnerID: otherID}}
	return NewViewer(user, who, active, moved, characters)
}

func event(seq int64, typ, audience string, scene *uuid.UUID, payload any) Event {
	raw, _ := json.Marshal(payload)
	return Event{CampaignID: campaignID, Seq: seq, SceneID: scene, Type: typ, Audience: audience, Payload: raw,
		ActorID: ptr(ownerID), CreatedAt: time.Unix(0, 0)}
}

// the vampire spawn the players know as "Hooded figure", looking friendly
var spawn = TokenRecord{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000d1"), SceneID: tavern, Kind: "marker",
	Name: ptr("Vampire Spawn"), PlayerName: ptr("Hooded figure"), Number: ptr(int32(3)), Disposition: "hostile",
	PlayerDisposition: ptr("friendly"), ImageURL: ptr("https://example.test/spawn.webp"), SizeCells: 1, Layer: "tokens"}

func sent(t *testing.T, outs []Outgoing) string {
	t.Helper()
	raw, err := json.Marshal(outs)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestPlayerNeverReceivesHiddenIdentity(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	for _, e := range []Event{
		event(1, TokenAdded, AudienceAll, ptr(tavern), tokenPayload{Token: spawn}),
		event(2, TokenUpdated, AudienceAll, ptr(tavern), tokenPayload{Token: spawn}),
	} {
		outs, _ := player.Apply(e)
		got := sent(t, outs)
		for _, secret := range []string{"Vampire Spawn", "hostile", "spawn.webp", "player_name", "player_disposition"} {
			if strings.Contains(got, secret) {
				t.Errorf("%s: a player's copy contains %q: %s", e.Type, secret, got)
			}
		}
		if !strings.Contains(got, "Hooded figure") || !strings.Contains(got, `"disposition":"friendly"`) {
			t.Errorf("%s: a player should see the shown name and disposition: %s", e.Type, got)
		}
		dmOuts, _ := dm.Apply(e)
		if got := sent(t, dmOuts); !strings.Contains(got, "Vampire Spawn") || !strings.Contains(got, `"player_name":"Hooded figure"`) {
			t.Errorf("%s: the DM sees the true name and what players see: %s", e.Type, got)
		}
	}
}

func TestDMLayer(t *testing.T) {
	ambush := spawn
	ambush.Layer = "dm"
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)

	added := event(1, TokenAdded, AudienceDMs, ptr(tavern), tokenPayload{Token: ambush})
	if outs, _ := player.Apply(added); len(outs) != 0 {
		t.Errorf("a DM-layer token reached a player: %s", sent(t, outs))
	}
	if outs, _ := dm.Apply(added); len(outs) != 1 {
		t.Errorf("the DM didn't get the DM-layer token")
	}

	// revealed: it appears for players
	revealed := event(2, TokenUpdated, AudienceAll, ptr(tavern), tokenPayload{Token: spawn, PreviousLayer: "dm"})
	if outs, _ := player.Apply(revealed); len(outs) != 1 || outs[0].Type != TokenAdded {
		t.Errorf("revealing a token should be token.added for players, got %s", sent(t, outs))
	}
	// hidden again: it disappears for players, with nothing but its id
	hidden := event(3, TokenUpdated, AudienceAll, ptr(tavern), tokenPayload{Token: ambush, PreviousLayer: "tokens"})
	outs, _ := player.Apply(hidden)
	if len(outs) != 1 || outs[0].Type != TokenRemoved || strings.Contains(sent(t, outs), "Hooded") {
		t.Errorf("hiding a token should be a bare token.removed for players, got %s", sent(t, outs))
	}
}

func TestSeenByWhoeverPlaysIt(t *testing.T) {
	// Ezmerelda is playerID's; otherID plays Ireena
	her := TokenRecord{ID: uuid.New(), SceneID: tavern, Kind: "character", CharacterID: ptr(ezmerelda),
		CharacterName: ptr("Ezmerelda"), Disposition: "party", SizeCells: 1, Layer: "tokens", SeenBy: access.SeenByPlayersOfIt}
	onDMLayer := her
	onDMLayer.Layer, onDMLayer.SeenBy = "dm", access.SeenByEveryone
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	for _, tok := range []TokenRecord{her, onDMLayer} {
		added := event(1, TokenAdded, tokenAudience(accessToken(tok)), ptr(tavern), tokenPayload{Token: tok})
		if added.Audience != AudienceAll {
			t.Fatalf("%s/%s: a token someone plays goes to every stream, got %s", tok.Layer, tok.SeenBy, added.Audience)
		}
		if outs, _ := player.Apply(added); len(outs) != 1 {
			t.Errorf("%s/%s: hidden from the player who plays it", tok.Layer, tok.SeenBy)
		}
		if outs, _ := other.Apply(added); len(outs) != 0 {
			t.Errorf("%s/%s: another player got it: %s", tok.Layer, tok.SeenBy, sent(t, outs))
		}
		at := accessToken(tok)
		moved := event(2, TokenMoved, tokenAudience(at), ptr(tavern), movePayload{TokenID: tok.ID, X: 2, Y: 3, Sight: sightOf(at)})
		if outs, _ := other.Apply(moved); len(outs) != 0 {
			t.Errorf("%s/%s: another player got its move", tok.Layer, tok.SeenBy)
		}
		outs, _ := player.Apply(moved)
		if got := sent(t, outs); len(outs) != 1 || strings.Contains(got, "sight") {
			t.Errorf("%s/%s: its player gets the move, without the sight facts: %s", tok.Layer, tok.SeenBy, got)
		}
	}
	// a monster only the DMs see stays theirs alone
	if got := tokenAudience(accessToken(TokenRecord{Kind: "marker", Layer: "dm"})); got != AudienceDMs {
		t.Errorf("a DM-layer token nobody plays goes to %s, want dms", got)
	}
}

func TestScenesFollowWhereTheViewerIs(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	inCrypt := event(1, TokenMoved, AudienceAll, ptr(crypt), movePayload{TokenID: spawn.ID, X: 1, Y: 1})
	if outs, _ := player.Apply(inCrypt); len(outs) != 0 {
		t.Error("a player in the tavern got the crypt's event")
	}
	if outs, _ := dm.Apply(inCrypt); len(outs) != 1 {
		t.Error("the DM gets every scene's events")
	}

	// the DM moves the player to the crypt; only they (and DMs) hear about it
	moved := event(2, MemberMoved, AudienceDMs, nil, memberMovedPayload{UserID: playerID, SceneID: ptr(crypt)})
	if outs, _ := player.Apply(moved); len(outs) != 1 || *player.Current() != crypt {
		t.Errorf("the moved player should be told and be in the crypt, now %v", player.Current())
	}
	if outs, _ := other.Apply(moved); len(outs) != 0 {
		t.Error("another player learned where someone was moved")
	}
	if outs, _ := player.Apply(inCrypt); len(outs) != 1 {
		t.Error("the player in the crypt now gets its events")
	}

	// switching the active scene brings everyone back together
	activated := event(3, SceneActivated, AudienceAll, nil, activatedPayload{SceneID: ptr(tavern), PreviousSceneID: ptr(tavern), MovedBack: []uuid.UUID{playerID}})
	outs, _ := player.Apply(activated)
	if *player.Current() != tavern || strings.Contains(sent(t, outs), "moved_back") {
		t.Errorf("after scene.activated the player is in the tavern without the DM's details: %v %s", player.Current(), sent(t, outs))
	}
}

func TestStreamEndsWhenAccessChanges(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	if _, effect := player.Apply(event(1, MemberUpdated, AudienceAll, nil, memberPayload{UserID: playerID, Role: "dm"})); effect != ReloadAndClose {
		t.Error("a player made a DM should reload as a DM")
	}
	if _, effect := player.Apply(event(2, MemberUpdated, AudienceAll, nil, memberPayload{UserID: otherID, Role: "dm"})); effect != Continue {
		t.Error("someone else's role change doesn't end this stream")
	}
	if _, effect := player.Apply(event(3, MemberLeft, AudienceAll, nil, memberPayload{UserID: playerID})); effect != Close {
		t.Error("a player who left keeps their stream")
	}
	if _, effect := player.Apply(event(4, CampaignDeleted, AudienceAll, nil, struct{}{})); effect != Close {
		t.Error("a deleted campaign keeps its streams")
	}
}

func TestCanMove(t *testing.T) {
	hers := TokenRecord{ID: uuid.New(), SceneID: tavern, Kind: "character", CharacterID: ptr(ezmerelda), Layer: "tokens", Disposition: "party"}
	raven := TokenRecord{ID: uuid.New(), SceneID: tavern, Kind: "marker", Name: ptr("Raven"), ControllerCharacterID: ptr(ezmerelda), Layer: "tokens", Disposition: "party"}
	ireenas := TokenRecord{ID: uuid.New(), SceneID: tavern, Kind: "character", CharacterID: ptr(ireena), Layer: "tokens", Disposition: "party"}
	cases := []struct {
		who  *Viewer
		tok  TokenRecord
		want bool
	}{
		{viewerFor(playerID, access.Player, ptr(tavern), nil), hers, true},
		{viewerFor(playerID, access.Player, ptr(tavern), nil), raven, true},
		{viewerFor(playerID, access.Player, ptr(tavern), nil), ireenas, false},
		{viewerFor(ownerID, access.DM, ptr(tavern), nil), ireenas, true},
	}
	for _, tc := range cases {
		view, ok := tc.who.Token(tc.tok)
		if !ok || view.CanMove != tc.want {
			t.Errorf("%s moving %v: can_move %v, want %v", tc.who.UserID, tc.tok.Name, view.CanMove, tc.want)
		}
	}
}

func TestCharacterAccessChanged(t *testing.T) {
	hers := uuid.New()
	raven := uuid.New()
	inCrypt := uuid.New()
	hidden := uuid.New()
	hiddenRecord := TokenRecord{ID: hidden, SceneID: tavern, Kind: "character", CharacterID: ptr(ezmerelda),
		CharacterName: ptr("Ezmerelda"), Disposition: "friendly", Layer: "dm", SizeCells: 1}
	tokens := func(record *TokenRecord) []accessChangedToken {
		return []accessChangedToken{
			{ID: hers, SceneID: tavern, Layer: "tokens", IsCharacter: true},
			{ID: raven, SceneID: tavern, Layer: "tokens"},
			{ID: inCrypt, SceneID: crypt, Layer: "tokens", IsCharacter: true},
			{ID: hidden, SceneID: tavern, Layer: "dm", IsCharacter: true, Record: record},
		}
	}
	changed := event(1, CharacterAccessChanged, AudienceAll, nil, accessPayload{CharacterID: ezmerelda, Tokens: tokens(&hiddenRecord)})
	nowEditor := []db.CampaignCharacterEditorsRow{{CharacterID: ezmerelda, OwnerID: playerID, Editor: true}, {CharacterID: ireena, OwnerID: otherID}}
	transferred := []db.CampaignCharacterEditorsRow{{CharacterID: ezmerelda, OwnerID: otherID}}
	types := func(outs []Outgoing) []string {
		out := make([]string, len(outs))
		for i, o := range outs {
			out[i] = o.Type
		}
		return out
	}
	lastHasTheSeq := func(t *testing.T, outs []Outgoing) {
		t.Helper()
		for i, o := range outs {
			want := int64(0)
			if i == len(outs)-1 {
				want = 1
			}
			if o.Seq != want || o.Data.Seq != want {
				t.Errorf("%s (message %d of %d) has seq %d, want %d", o.Type, i+1, len(outs), o.Seq, want)
			}
		}
	}

	// ireena's player was just made an editor of ezmerelda; their stream reloaded the facts
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	if !other.NeedsCharacters(changed) {
		t.Fatal("a player's stream should reload its can_move facts")
	}
	other.SetCharacters(nowEditor)
	outs, effect := other.Apply(changed)
	got := sent(t, outs)
	if effect != Continue || strings.Join(types(outs), ",") != TokenAdded+","+TokenCanMove {
		t.Fatalf("want token.added then token.can_move, got %s", got)
	}
	lastHasTheSeq(t, outs)
	// the DM-layer one arrives whole: a token is never hidden from whoever plays it
	if !strings.Contains(got, `"id":"`+hidden.String()+`"`) || !strings.Contains(got, `"name":"Ezmerelda"`) {
		t.Errorf("the hidden token should arrive with what's drawn: %s", got)
	}
	for _, want := range []uuid.UUID{hers, raven} {
		if !strings.Contains(got, `{"token_id":"`+want.String()+`","can_move":true}`) {
			t.Errorf("%s should now be movable: %s", want, got)
		}
	}
	if strings.Contains(got, `{"token_id":"`+hidden.String()+`"`) || strings.Contains(got, inCrypt.String()) {
		t.Errorf("no can_move for the arriving token, nor for one on another scene: %s", got)
	}

	// the owner, removed as owner by a transfer: no longer movable, and the DM-layer one goes
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	player.SetCharacters(transferred)
	outs, _ = player.Apply(changed)
	got = sent(t, outs)
	if strings.Join(types(outs), ",") != TokenRemoved+","+TokenCanMove {
		t.Fatalf("want token.removed then token.can_move, got %s", got)
	}
	lastHasTheSeq(t, outs)
	if !strings.Contains(got, `"payload":{"token_id":"`+hidden.String()+`"}`) {
		t.Errorf("the old owner should lose the DM-layer one: %s", got)
	}
	if !strings.Contains(got, `{"token_id":"`+hers.String()+`","can_move":false}`) {
		t.Errorf("after the transfer the old owner can't move her: %s", got)
	}

	// only a removal: it carries the seq itself
	onlyHidden := event(1, CharacterAccessChanged, AudienceAll, nil, accessPayload{CharacterID: ezmerelda,
		Tokens: []accessChangedToken{{ID: hidden, SceneID: tavern, Layer: "dm", IsCharacter: true, Record: &hiddenRecord}}})
	player = viewerFor(playerID, access.Player, ptr(tavern), nil)
	player.SetCharacters(transferred)
	outs, _ = player.Apply(onlyHidden)
	if len(outs) != 1 || outs[0].Type != TokenRemoved {
		t.Fatalf("want one token.removed, got %s", sent(t, outs))
	}
	lastHasTheSeq(t, outs)

	// an event logged before it carried records: as before, only can_move
	old := event(1, CharacterAccessChanged, AudienceAll, nil, accessPayload{CharacterID: ezmerelda, Tokens: tokens(nil)})
	other = viewerFor(otherID, access.Player, ptr(tavern), nil)
	other.SetCharacters(nowEditor)
	outs, _ = other.Apply(old)
	if got = sent(t, outs); len(outs) != 1 || outs[0].Type != TokenCanMove {
		t.Fatalf("want one token.can_move for an old event, got %s", got)
	}

	// the reload failed: the facts didn't change, so nothing arrives or goes
	other = viewerFor(otherID, access.Player, ptr(tavern), nil)
	outs, _ = other.Apply(changed)
	if got = sent(t, outs); len(outs) != 1 || outs[0].Type != TokenCanMove || strings.Contains(got, hidden.String()) {
		t.Fatalf("without a reload, want only can_move for what it sees, got %s", got)
	}

	// DMs move everything: nothing to reload, nothing sent
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	if dm.NeedsCharacters(changed) {
		t.Error("a DM's stream doesn't need to reload")
	}
	if outs, _ := dm.Apply(changed); len(outs) != 0 {
		t.Errorf("a DM was sent %s", sent(t, outs))
	}
}

func TestPlayersDontGetTheTree(t *testing.T) {
	parent := uuid.New()
	s := SceneView{ID: tavern, ParentID: &parent, SortOrder: 4, Name: "Blood on the Vine", StartSavedAt: ptr("2026-12-02T20:00:00Z")}
	if got := viewerFor(playerID, access.Player, ptr(tavern), nil).Scene(s); got.ParentID != nil || got.SortOrder != 0 || got.StartSavedAt != nil {
		t.Errorf("a player's copy of a scene has its place in the tree or its start layout: %+v", got)
	}
	if got := viewerFor(ownerID, access.DM, ptr(tavern), nil).Scene(s); got.ParentID == nil || got.StartSavedAt == nil {
		t.Error("the DM's copy lost its parent or its start layout")
	}
}

func TestStartLayout(t *testing.T) {
	inTavern := viewerFor(playerID, access.Player, ptr(tavern), nil)
	inCrypt := viewerFor(otherID, access.Player, ptr(tavern), ptr(crypt))
	dm := viewerFor(ownerID, access.DM, ptr(crypt), nil)

	saved := event(1, SceneStartSaved, AudienceDMs, ptr(tavern), startSavedPayload{StartSavedAt: "2026-12-02T20:00:00Z", Tokens: 6})
	if outs, _ := inTavern.Apply(saved); len(outs) != 0 {
		t.Errorf("a player was told a start layout was saved: %s", sent(t, outs))
	}
	if outs, _ := dm.Apply(saved); len(outs) != 1 {
		t.Error("a DM wasn't told the start layout was saved")
	}

	reset := event(2, SceneReset, AudienceAll, ptr(tavern), struct{}{})
	if outs, _ := inTavern.Apply(reset); len(outs) != 1 || outs[0].Type != SceneReset {
		t.Errorf("a player on the scene should get scene.reset, got %s", sent(t, outs))
	}
	if outs, _ := inCrypt.Apply(reset); len(outs) != 0 {
		t.Errorf("a player on another scene got its reset: %s", sent(t, outs))
	}
	if outs, _ := dm.Apply(reset); len(outs) != 1 {
		t.Error("DMs get every scene's reset; their tabs pick")
	}
}
