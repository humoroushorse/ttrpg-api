package tabletop

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/access"
)

func TestNormalizeRuns(t *testing.T) {
	runs, count, err := normalizeRuns([]CellRun{{2, 4, 6}, {0, 0, 1}, {2, 1, 3}, {2, 5, 9}, {0, 1, 1}}, 10, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []CellRun{{0, 0, 1}, {2, 1, 9}}
	if len(runs) != len(want) || runs[0] != want[0] || runs[1] != want[1] || count != 11 {
		t.Errorf("sorted by row, touching and overlapping runs merged: got %v (%d cells), want %v (11)", runs, count, want)
	}
	for _, bad := range [][]CellRun{nil, {{5, 0, 0}}, {{0, -1, 2}}, {{0, 3, 2}}, {{0, 0, 10}}} {
		if _, _, err := normalizeRuns(bad, 10, 5); err == nil {
			t.Errorf("%v: off the scene, backwards or empty is refused", bad)
		}
	}
	whole := make([]CellRun, 101)
	for y := range whole {
		whole[y] = CellRun{int32(y), 0, 99}
	}
	if _, _, err := normalizeRuns(whole, 100, 101); err == nil || !strings.Contains(err.Error(), "at most 10000") {
		t.Errorf("more than 10,000 cells is refused: %v", err)
	}
}

func TestAreaAsEachViewerSeesIt(t *testing.T) {
	trap := AreaRecord{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000a9"), SceneID: tavern, Kind: "trap",
		Name: "Pit trap", Active: true, Shown: false, Cells: []CellRun{{3, 3, 3}}}
	player := viewerFor(playerID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(tavern), nil)

	if outs, _ := player.Apply(event(1, AreaAdded, AudienceAll, ptr(tavern), areaPayload{Area: trap})); len(outs) != 0 {
		t.Errorf("a hidden trap never reaches players: %s", sent(t, outs))
	}
	if outs, _ := dm.Apply(event(1, AreaAdded, AudienceAll, ptr(tavern), areaPayload{Area: trap})); len(outs) != 1 {
		t.Error("the DMs get it")
	}

	hidden := false
	trap.Shown = true
	outs, _ := player.Apply(event(2, AreaUpdated, AudienceAll, ptr(tavern), areaPayload{Area: trap, WasSeen: &hidden}))
	if len(outs) != 1 || outs[0].Type != AreaAdded || !strings.Contains(sent(t, outs), "Pit trap") {
		t.Errorf("shown to players, it arrives as area.added: %s", sent(t, outs))
	}
	seen := true
	trap.Active = false
	outs, _ = player.Apply(event(3, AreaUpdated, AudienceAll, ptr(tavern), areaPayload{Area: trap, WasSeen: &seen}))
	if len(outs) != 1 || outs[0].Type != AreaRemoved || strings.Contains(sent(t, outs), "Pit trap") {
		t.Errorf("switched off, players are told only that it went: %s", sent(t, outs))
	}
	removed := event(4, AreaRemoved, AudienceAll, ptr(tavern), areaRemovedPayload{AreaID: trap.ID, WasSeen: false})
	if outs, _ := player.Apply(removed); len(outs) != 0 {
		t.Errorf("removing one they never saw tells them nothing: %s", sent(t, outs))
	}
	elsewhere := viewerFor(playerID, access.Player, ptr(crypt), nil)
	if outs, _ := elsewhere.Apply(event(5, AreaAdded, AudienceAll, ptr(tavern), areaPayload{Area: AreaRecord{ID: trap.ID,
		SceneID: tavern, Kind: "other", Name: "Fountain", Active: true, Shown: true}})); len(outs) != 0 {
		t.Errorf("another scene's areas aren't sent: %s", sent(t, outs))
	}
}

func TestFootprintAndTraps(t *testing.T) {
	if got := footprint(2, 3, 1); len(got) != 1 || got[0] != [2]int32{2, 3} {
		t.Errorf("a Medium token covers its own cell: %v", got)
	}
	if got := footprint(2, 3, 2); len(got) != 4 {
		t.Errorf("a Large token covers 2 × 2: %v", got)
	}
	if got := footprint(2.5, 3.5, 0.5); len(got) != 1 || got[0] != [2]int32{2, 3} {
		t.Errorf("a Tiny token off the grid covers the cell it's in: %v", got)
	}
	pit := []CellRun{{3, 2, 2}}
	if !covers(pit, footprint(1, 2, 2)) || covers(pit, footprint(0, 0, 1)) {
		t.Error("a trap is entered when any cell of the footprint is on it")
	}
}

func TestSpellAreaStaysWithItsCaster(t *testing.T) {
	spike := AreaRecord{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000aa"), SceneID: tavern, Kind: "spell",
		Name: "Spike Growth (Ezmerelda)", Active: true, Shown: false, Cells: []CellRun{{1, 1, 4}},
		CasterCharacterID: ptr(ezmerelda), SpellName: ptr("Spike Growth")}
	caster := viewerFor(playerID, access.Player, ptr(tavern), nil)
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	if _, ok := caster.Area(spike); !ok {
		t.Error("the caster's player sees their spell area, hidden or not")
	}
	if _, ok := other.Area(spike); ok {
		t.Error("another player doesn't see it while it's hidden")
	}
	gone := event(1, AreaRemoved, AudienceAll, ptr(tavern), areaRemovedPayload{AreaID: spike.ID, WasSeen: false,
		WasActive: true, CasterCharacterID: ptr(ezmerelda)})
	if outs, _ := caster.Apply(gone); len(outs) != 1 {
		t.Error("its caster's player is told it went")
	}
	if outs, _ := other.Apply(gone); len(outs) != 0 {
		t.Errorf("the other player isn't: %s", sent(t, outs))
	}
}
