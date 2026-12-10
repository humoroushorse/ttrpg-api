package tabletop

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func TestIsAway(t *testing.T) {
	cases := []struct {
		name      string
		playersAt []uuid.UUID
		want      bool
	}{
		{"nobody plays it, or a DM does", nil, false},
		{"its player is on its scene", []uuid.UUID{tavern}, false},
		{"one of its players is", []uuid.UUID{crypt, tavern}, false},
		{"its players are elsewhere", []uuid.UUID{crypt}, true},
		{"its players are on no scene", []uuid.UUID{}, true},
	}
	for _, tc := range cases {
		if got := isAway(tc.playersAt, tavern); got != tc.want {
			t.Errorf("%s: away %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAwayTokenAsEachViewerSeesIt(t *testing.T) {
	away := TokenRecord{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000e1"), SceneID: tavern, Kind: "character",
		CharacterID: ptr(ezmerelda), CharacterName: ptr("Ezmerelda"), Disposition: "party", SizeCells: 1, Layer: "tokens",
		PlayersAt: []uuid.UUID{crypt}}
	player := viewerFor(otherID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)

	seen, _ := player.Token(away)
	if !seen.Away || seen.AwayIn != nil {
		t.Errorf("players see it away, not where its player went: %+v", seen)
	}
	known, _ := dm.Token(away)
	if !known.Away || len(known.AwayIn) != 1 || known.AwayIn[0] != crypt {
		t.Errorf("DMs see it away, in the crypt: %+v", known)
	}
	away.PlayersAt = nil
	if here, _ := dm.Token(away); here.Away {
		t.Error("a token nobody plays never looks away")
	}
}

func TestTokenAwayEvent(t *testing.T) {
	ambush := access.Token{ID: spawn.ID, Layer: access.LayerDM}
	shown := access.Token{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000e2"), Layer: access.LayerTokens,
		CharacterID: ptr(ireena)}
	e := event(1, TokenAway, AudienceAll, ptr(tavern), awayPayload{Tokens: []awayChange{
		{TokenID: shown.ID, Away: true, AwayIn: []uuid.UUID{crypt}, Sight: sightOf(shown)},
		{TokenID: ambush.ID, Away: true, AwayIn: []uuid.UUID{crypt}, Sight: sightOf(ambush)},
	}})
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	outs, _ := player.Apply(e)
	got := sent(t, outs)
	if len(outs) != 1 || !strings.Contains(got, shown.ID.String()) || strings.Contains(got, ambush.ID.String()) {
		t.Errorf("a player gets the change for the token they see, not the DM-layer one: %s", got)
	}
	if strings.Contains(got, "away_in") || strings.Contains(got, crypt.String()) || strings.Contains(got, "sight") {
		t.Errorf("a player isn't told where the players are: %s", got)
	}
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	if outs, _ := dm.Apply(e); !strings.Contains(sent(t, outs), crypt.String()) {
		t.Errorf("DMs are told where: %s", sent(t, outs))
	}
	elsewhere := viewerFor(playerID, access.Player, ptr(crypt), nil)
	if outs, _ := elsewhere.Apply(e); len(outs) != 0 {
		t.Errorf("a player on another scene gets nothing: %s", sent(t, outs))
	}
}

func TestTurnsSkipThoseMovedAway(t *testing.T) {
	first, away, last := uuid.MustParse("00000000-0000-0000-0000-0000000000f1"),
		uuid.MustParse("00000000-0000-0000-0000-0000000000f2"), uuid.MustParse("00000000-0000-0000-0000-0000000000f3")
	f := &fight{combatants: []db.DndVttCombatant{
		{ID: first, Sort: 0}, {ID: away, Sort: 1, MovedAway: true}, {ID: last, Sort: 2},
	}}
	if len(f.slots()) != 3 || len(f.turnSlots()) != 2 {
		t.Fatalf("a combatant moved to Away keeps its place but leaves the order: %v, %v", f.slots(), f.turnSlots())
	}
	next, ok := nextTurn(f.turnSlots(), turnAt(1, Slot{ID: first, Sort: 0}))
	if !ok || !next.is(last) {
		t.Errorf("Next turn skips the one moved to Away: got %+v", next)
	}
	back, ok := previousTurn(f.turnSlots(), turnAt(1, Slot{ID: last, Sort: 2}))
	if !ok || !back.is(first) {
		t.Errorf("Previous turn skips it too: got %+v", back)
	}

	cb := db.DndVttCombatant{ID: away, MovedAway: true, Initiative: ptr(int32(14)), Roll: ptr(int32(11))}
	backFromAway(&cb)
	if cb.MovedAway || cb.Initiative != nil || cb.Roll != nil {
		t.Errorf("coming back asks for initiative again: %+v", cb)
	}
}
