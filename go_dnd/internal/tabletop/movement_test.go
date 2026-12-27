package tabletop

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func pathFields(t *testing.T, path any) fields {
	t.Helper()
	raw, err := json.Marshal(path)
	if err != nil {
		t.Fatal(err)
	}
	return fields{"path": raw}
}

func TestReadPath(t *testing.T) {
	if path, err := readPath(fields{}); err != nil || path != nil {
		t.Errorf("no path: the straight way (%v, %v)", path, err)
	}
	path, err := readPath(pathFields(t, [][2]int{{2, 2}, {3, 3}, {4, 3}}))
	if err != nil || len(path) != 3 {
		t.Errorf("a diagonal then a straight step: %v %v", path, err)
	}
	for name, bad := range map[string][][2]int{
		"a jump":       {{2, 2}, {4, 2}},
		"standing":     {{2, 2}, {2, 2}},
		"one square":   {{2, 2}},
		"no squares":   {},
		"a long jump ": {{0, 0}, {1, 1}, {9, 9}},
	} {
		if _, err := readPath(pathFields(t, bad)); statusOf(err) != http.StatusUnprocessableEntity {
			t.Errorf("%s is refused, got %v", name, err)
		}
	}
}

func TestMoveCostWithoutAPath(t *testing.T) {
	c := &command{scene: db.DndVttScene{GridType: "square", GridDistance: 5}}
	tok := db.DndVttSceneToken{X: 2, Y: 2, SizeCells: 1}
	// 5-5-5: three squares right and two down is three steps
	if feet, err := c.costOf(tok, 5, 4, nil); err != nil || feet != 15 {
		t.Errorf("the straight way, diagonals as one: %d %v", feet, err)
	}
	c.scene.GridDistance = 1.5
	if feet, _ := c.costOf(tok, 4, 2, nil); feet != 3 {
		t.Errorf("in the scene's units (1.5 m a square): %d", feet)
	}
	gridless := &command{scene: db.DndVttScene{GridType: "none", GridDistance: 5}}
	if feet, _ := gridless.costOf(tok, 5, 6, nil); feet != 25 {
		t.Errorf("gridless, the line's length (3-4-5 squares): %d", feet)
	}
	if _, err := c.costOf(tok, 4, 2, [][2]int{{1, 2}, {2, 2}}); statusOf(err) != http.StatusUnprocessableEntity {
		t.Errorf("a path that starts elsewhere is refused, got %v", err)
	}
}

func TestOnCells(t *testing.T) {
	mud := map[[2]int]bool{{5, 5}: true}
	if !onCells(mud, [2]int{5, 5}, 1) || onCells(mud, [2]int{4, 5}, 1) {
		t.Error("a Medium creature is in the mud only on its square")
	}
	if !onCells(mud, [2]int{4, 4}, 2) {
		t.Error("a Large one is when any of its four squares is")
	}
}

func TestFeetLeft(t *testing.T) {
	if feetLeft(db.DndVttCombatant{MovementUsed: 10}) != nil {
		t.Error("no speed known: no limit")
	}
	if left := feetLeft(db.DndVttCombatant{Speed: ptr(int32(30)), MovementExtra: 30, MovementUsed: 45}); left == nil || *left != 15 {
		t.Errorf("30 ft and a Dash, 45 moved: 15 left, got %v", left)
	}
}

func TestAllowMove(t *testing.T) {
	fightOf := func(used int32) *fight {
		return &fight{combatants: []db.DndVttCombatant{{ID: uuid.New(), Speed: ptr(int32(30)), MovementUsed: used}}}
	}
	player := &command{who: access.CampaignFrom(campaignID, playerID, ownerID, ptr(string(access.Player)), nil)}
	dm := &command{who: access.CampaignFrom(campaignID, ownerID, ownerID, ptr(string(access.DM)), nil)}
	if err := player.allowMove(moveCost{feet: 10, f: fightOf(20), i: 0}); err != nil {
		t.Errorf("10 ft with 10 left: %v", err)
	}
	err := player.allowMove(moveCost{feet: 15, f: fightOf(20), i: 0})
	if statusOf(err) != http.StatusConflict || codeOf(err) != ErrorPastSpeed {
		t.Errorf("past its speed, a player is asked to ask the DM: %v", err)
	}
	if err := player.allowMove(moveCost{feet: 500, i: -1}); err != nil {
		t.Errorf("not its turn: not counted, %v", err)
	}
	if err := dm.allowMove(moveCost{feet: 15, f: fightOf(20), i: 0}); err != nil || len(dm.warnings) != 1 {
		t.Errorf("a DM's move goes, with a warning: %v %v", err, dm.warnings)
	}
}

func TestMoveRefusedGoesToWhoAsked(t *testing.T) {
	asker := viewerFor(playerID, access.Player, ptr(tavern), nil)
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)
	e := event(1, MoveRefused, AudienceAll, ptr(tavern), moveRefusedPayload{RequestID: uuid.New(), UserID: playerID,
		TokenID: uuid.New()})
	if outs, _ := asker.Apply(e); len(outs) != 1 {
		t.Error("the player who asked hears no")
	}
	if outs, _ := dm.Apply(e); len(outs) != 1 {
		t.Error("so do the DMs")
	}
	if outs, _ := other.Apply(e); len(outs) != 0 {
		t.Errorf("another player doesn't: %s", sent(t, outs))
	}
}

// A sheet with a walking speed of 0 (Grappled) has a speed of 0, so moving is limited; a sheet with none (no
// species) has none, so it isn't.
func TestSpeedOfGrappled(t *testing.T) {
	id := uuid.New()
	for _, c := range []struct {
		name  string
		stats CharacterStats
		want  *int32
	}{
		{"grappled", CharacterStats{Speed: 0, HasSpeed: true}, ptr(int32(0))},
		{"no species", CharacterStats{}, nil},
		{"walking", CharacterStats{Speed: 30, HasSpeed: true}, ptr(int32(30))},
	} {
		cmd := &command{ctx: context.Background(), stats: func(context.Context, uuid.UUID) (CharacterStats, error) {
			return c.stats, nil
		}}
		got, err := cmd.speedOf(TokenRecord{CharacterID: &id})
		if err != nil || (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: %v %v, want %v", c.name, got, err, c.want)
		}
	}
}
