package tabletop

import (
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
)

func curtain(seq int64, down bool, lifted ...uuid.UUID) Event {
	if lifted == nil {
		lifted = []uuid.UUID{}
	}
	return event(seq, CurtainChanged, AudienceAll, nil, CurtainView{Down: down, LiftedUserIDs: lifted})
}

func TestCurtainChangesReloadOnlyThoseItChanges(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)

	for _, v := range []*Viewer{player, other} {
		if outs, action := v.Apply(curtain(1, true)); len(outs) != 0 || action != ReloadForCurtain {
			t.Errorf("the curtain coming down reloads each player, sending nothing else: %s, %v", sent(t, outs), action)
		}
	}
	if outs, action := dm.Apply(curtain(1, true)); len(outs) != 1 || action != Continue || dm.Curtained() {
		t.Errorf("a DM gets curtain.changed whole and is never behind it: %s, %v", sent(t, outs), action)
	}

	// lifted for the player only: they reload; the other player isn't told
	if _, action := player.Apply(curtain(2, true, playerID)); action != ReloadForCurtain || player.Curtained() {
		t.Errorf("lifting it for a player reloads them onto the scene: %v", action)
	}
	if outs, action := other.Apply(curtain(2, true, playerID)); len(outs) != 0 || action != Continue || !other.Curtained() {
		t.Errorf("lifting it for someone else sends a curtained player nothing: %s, %v", sent(t, outs), action)
	}

	// up for everyone: only the one still behind it reloads
	if _, action := player.Apply(curtain(3, false)); action != Continue {
		t.Errorf("a player it was lifted for doesn't reload when it goes up: %v", action)
	}
	if _, action := other.Apply(curtain(3, false)); action != ReloadForCurtain || other.Curtained() {
		t.Errorf("the curtain going up reloads those behind it: %v", action)
	}
}

func TestCurtainedPlayerGetsNoSceneEvents(t *testing.T) {
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	player.Curtain = true
	for _, e := range []Event{
		event(1, TokenAdded, AudienceAll, ptr(tavern), tokenPayload{Token: spawn}),
		event(2, TokenMoved, AudienceAll, ptr(tavern), movePayload{TokenID: spawn.ID, X: 1, Y: 1}),
		event(3, SceneUpdated, AudienceAll, ptr(tavern), map[string]any{}),
		event(5, SceneActivated, AudienceAll, nil, activatedPayload{SceneID: ptr(crypt)}),
		event(6, MemberMoved, AudienceDMs, nil, memberMovedPayload{UserID: playerID, SceneID: ptr(tavern)}),
		event(7, CharacterUpdated, AudienceAll, nil, characterUpdatedPayload{CharacterID: ireena}),
	} {
		if outs, _ := player.Apply(e); len(outs) != 0 {
			t.Errorf("%s reached a player behind the curtain: %s", e.Type, sent(t, outs))
		}
	}
	if _, ok := player.Live(event(0, Ping, AudienceAll, ptr(tavern), pingPayload{X: 1, Y: 1, UserID: ownerID})); ok {
		t.Error("a ping reached a player behind the curtain")
	}
	if current := player.Current(); current == nil || *current != tavern {
		t.Errorf("behind the curtain, the player still follows where they're sent (the tavern), got %v", current)
	}

	own := event(8, CharacterUpdated, AudienceAll, nil, characterUpdatedPayload{CharacterID: ezmerelda,
		State: PlayState{Current: ptr(int32(5))}})
	if outs, _ := player.Apply(own); len(outs) != 1 {
		t.Error("a player behind the curtain still gets their own character's hit points")
	}
	if outs, _ := player.Apply(event(9, TableUpdated, AudienceAll, nil, tableSettingsPayload{})); len(outs) != 1 {
		t.Error("and the table's settings")
	}
	if got := player.ownCharacters(); len(got) != 1 || got[0] != ezmerelda {
		t.Errorf("their own characters are the ones they may change: %v", got)
	}
}

func TestCharacterCommandsBehindTheCurtain(t *testing.T) {
	cases := []struct {
		typ  string
		body fields
		want bool
	}{
		{HealthUpdate, fields{"character_id": nil, "damage": nil}, true},
		{EffectAdd, fields{"character_id": nil}, true},
		{ConcentrationDrop, fields{"character_id": nil}, true},
		{HealthUpdate, fields{"token_id": nil}, false},
		{HealthUpdate, fields{"character_id": nil, "token_id": nil}, false},
		{TokenMove, fields{"character_id": nil}, false},
		{SpellCast, fields{"character_id": nil, "spell_id": nil}, true},
		{SpellCast, fields{"character_id": nil, "area": nil}, false},
		{SpellEnd, fields{"active_spell_id": nil}, true},
		{SpellPlace, fields{"active_spell_id": nil, "area": nil}, false},
		{Rest, fields{"character_ids": nil, "rest": nil}, true},
		{Ping, fields{}, false},
	}
	for _, tc := range cases {
		if got := characterCommand(tc.typ, tc.body); got != tc.want {
			t.Errorf("%s %v: a change to a character is %v, want %v", tc.typ, tc.body, got, tc.want)
		}
	}
}
