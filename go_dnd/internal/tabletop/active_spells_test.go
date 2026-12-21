package tabletop

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/jackc/pgx/v5/pgtype"
)

// Spirit Guardians, cast by Ezmerelda at 3rd level in round 2
var guardians = db.DndVttActiveSpellView{ID: uuid.MustParse("00000000-0000-0000-0000-0000000000e1"),
	CampaignID: campaignID, CharacterID: ezmerelda, SpellID: ptr(uuid.MustParse("00000000-0000-0000-0000-0000000000e2")),
	SpellName: "Spirit Guardians", Level: 3, Slot: SlotSpell, Concentration: true, Placement: PlacementPlaced,
	Duration: []byte(`{"amount":10,"unit":"minutes"}`), CastSceneID: ptr(tavern), CastRound: ptr(int32(2)),
	CreatedAt: pgtype.Timestamptz{Time: time.Unix(100, 0), Valid: true}}

func TestActiveSpellRecord(t *testing.T) {
	area := uuid.New()
	got := activeSpellRecord(guardians, []uuid.UUID{area})
	if got.Duration == nil || got.Duration.Amount != 10 || got.Duration.Unit != "minutes" {
		t.Errorf("the duration comes from its column: %+v", got.Duration)
	}
	if len(got.AreaIDs) != 1 || got.AreaIDs[0] != area || *got.CastRound != 2 || got.Level != 3 {
		t.Errorf("as cast: %+v", got)
	}
	bare := guardians
	bare.Duration = nil
	if got := activeSpellRecord(bare, nil); got.Duration != nil || got.AreaIDs == nil {
		t.Errorf("no duration, and no areas as an empty list: %+v", got)
	}
}

func TestActiveSpellEventsGoToWhoSeesTheCaster(t *testing.T) {
	owner := viewerFor(playerID, access.Player, ptr(tavern), nil) // plays ezmerelda
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	dm := viewerFor(ownerID, access.DM, ptr(crypt), nil)
	started := event(1, SpellStarted, AudienceAll, nil, activeSpellPayload{Spell: activeSpellRecord(guardians, nil)})
	ended := event(2, SpellEnded, AudienceAll, nil, activeSpellEndedPayload{ActiveSpellID: guardians.ID,
		CharacterID: ezmerelda, SpellName: guardians.SpellName, Reason: EndedByConcentration})
	for _, e := range []Event{started, ended} {
		if got := sent(t, mustApply(t, owner, e)); !strings.Contains(got, "Spirit Guardians") {
			t.Errorf("%s: her player gets it: %s", e.Type, got)
		}
		if got := sent(t, mustApply(t, dm, e)); !strings.Contains(got, "Spirit Guardians") {
			t.Errorf("%s: the DMs get it, on whatever scene: %s", e.Type, got)
		}
		if outs, _ := other.Apply(e); len(outs) != 0 {
			t.Errorf("%s: another player isn't told: %s", e.Type, sent(t, outs))
		}
	}
}
