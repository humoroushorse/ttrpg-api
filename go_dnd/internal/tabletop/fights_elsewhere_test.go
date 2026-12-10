package tabletop

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
)

func TestFightOnAnotherSceneFollowsItsPlayers(t *testing.T) {
	encounterID := uuid.MustParse("00000000-0000-0000-0000-0000000000c9")
	hers := CombatantRecord{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000ca"),
		TokenID: uuid.MustParse("00000000-0000-0000-0000-0000000000cb"), Layer: access.LayerTokens, Kind: "character",
		CharacterID: ptr(ezmerelda), Face: &CombatantLook{Kind: "character", Name: "Ezmerelda"}}
	ghoul := CombatantRecord{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000cc"),
		TokenID: uuid.MustParse("00000000-0000-0000-0000-0000000000cd"), Layer: access.LayerTokens, Kind: "marker",
		Face: &CombatantLook{Kind: "marker", Name: "Ghoul"}}
	started := event(1, EncounterStarted, AudienceAll, ptr(crypt), encounterStartedPayload{
		Encounter: EncounterRecord{ID: encounterID, SceneID: crypt}, Combatants: []CombatantRecord{hers, ghoul}})
	turned := event(2, EncounterTurned, AudienceAll, ptr(crypt), turnedPayload{EncounterID: encounterID, Round: 1,
		CombatantID: &ghoul.ID})
	token := event(3, TokenMoved, AudienceAll, ptr(crypt), movePayload{TokenID: ghoul.TokenID, X: 1, Y: 1})

	// her player is in the tavern; the other player too, with no one in the fight
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)

	outs, _ := player.Apply(started)
	if got := sent(t, outs); len(outs) != 1 || !strings.Contains(got, "Ghoul") {
		t.Errorf("a player in a fight on another scene gets it, with who's in it as players see them: %s", got)
	}
	if outs, _ := player.Apply(turned); len(outs) != 1 {
		t.Error("and its turns")
	}
	if outs, _ := player.Apply(token); len(outs) != 0 {
		t.Errorf("but not the rest of that scene: %s", sent(t, outs))
	}
	for _, e := range []Event{started, turned} {
		if outs, _ := other.Apply(e); len(outs) != 0 {
			t.Errorf("%s: a player in no fight there gets nothing of it: %s", e.Type, sent(t, outs))
		}
	}

	// out of the fight: its events stop
	left := event(4, EncounterUpdated, AudienceAll, ptr(crypt), encounterUpdatedPayload{EncounterID: encounterID,
		Removed: []uuid.UUID{hers.ID}})
	if outs, _ := player.Apply(left); len(outs) != 1 {
		t.Error("they're told their combatant left")
	}
	if outs, _ := player.Apply(turned); len(outs) != 0 {
		t.Errorf("then no more of it: %s", sent(t, outs))
	}
}

func TestFightEndsForThoseInIt(t *testing.T) {
	encounterID := uuid.MustParse("00000000-0000-0000-0000-0000000000c9")
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	player.fights = map[uuid.UUID]map[uuid.UUID]bool{encounterID: {uuid.New(): true}}
	player.fightScenes = map[uuid.UUID]uuid.UUID{encounterID: crypt}
	ended := event(1, EncounterEnded, AudienceAll, ptr(crypt), encounterEndedPayload{EncounterID: encounterID, Rounds: 3})
	if outs, _ := player.Apply(ended); len(outs) != 1 || player.inFight(encounterID) {
		t.Errorf("a fight elsewhere they were in tells them it ended, and they stop following it: %s", sent(t, outs))
	}
	if scenes := player.fightScenesElsewhere(); len(scenes) != 0 {
		t.Errorf("no fights elsewhere left: %v", scenes)
	}
}
