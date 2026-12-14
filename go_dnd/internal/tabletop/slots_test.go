package tabletop

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
)

func statusOf(err error) int {
	var answer *httpx.Error
	if !errors.As(err, &answer) {
		return 0
	}
	return answer.Status
}

func TestSpendingSlots(t *testing.T) {
	// a 5th-level wizard: four 1st, three 2nd, two 3rd
	wizard := &CharacterStats{Slots: []int{4, 3, 2}}
	warlock := &CharacterStats{PactSlots: 2, PactSlotLevel: 3}
	fresh := PlayState{}

	after, err := spend(fresh, wizard, SlotSpell, 3)
	if err != nil || !slices.Equal(after.SlotsUsed, []int16{0, 0, 1}) {
		t.Errorf("a 3rd-level cast spends one 3rd-level slot, growing the list: %v %v", after.SlotsUsed, err)
	}
	if fresh.SlotsUsed != nil {
		t.Error("spend changed the state it was given")
	}
	spent := PlayState{SlotsUsed: []int16{0, 0, 2}}
	if _, err := spend(spent, wizard, SlotSpell, 3); statusOf(err) != http.StatusConflict {
		t.Errorf("no 3rd-level slot left is a 409, got %v", err)
	}
	if _, err := spend(spent, wizard, SlotSpell, 4); statusOf(err) != http.StatusConflict {
		t.Errorf("a level the sheet has no slots of is a 409, got %v", err)
	}
	if after, err := spend(spent, nil, SlotSpell, 3); err != nil || after.SlotsUsed[2] != 3 {
		t.Errorf("an unreadable sheet doesn't block the cast: %v %v", after.SlotsUsed, err)
	}
	if after, err := spend(spent, wizard, SlotNone, 3); err != nil || !slices.Equal(after.SlotsUsed, spent.SlotsUsed) {
		t.Errorf("cast without a slot spends none: %v %v", after.SlotsUsed, err)
	}
	if _, err := spend(fresh, wizard, SlotSpell, 0); statusOf(err) != http.StatusUnprocessableEntity {
		t.Errorf("a cantrip spends no slot, got %v", err)
	}
	if after, err := spend(fresh, wizard, SlotNone, 0); err != nil || after.SlotsUsed != nil {
		t.Errorf("a cantrip cast as one: %v %v", after.SlotsUsed, err)
	}

	if after, err := spend(fresh, warlock, SlotPact, 3); err != nil || after.PactSlotsUsed != 1 || after.SlotsUsed != nil {
		t.Errorf("a pact cast spends a pact slot only: %+v %v", after, err)
	}
	if _, err := spend(fresh, warlock, SlotPact, 2); statusOf(err) != http.StatusUnprocessableEntity {
		t.Errorf("pact slots cast at their own level, got %v", err)
	}
	if _, err := spend(PlayState{PactSlotsUsed: 2}, warlock, SlotPact, 3); statusOf(err) != http.StatusConflict {
		t.Errorf("no pact slot left is a 409, got %v", err)
	}
	if _, err := spend(fresh, wizard, SlotPact, 3); statusOf(err) != http.StatusUnprocessableEntity {
		t.Errorf("a wizard has no pact slots, got %v", err)
	}
	if _, err := spend(fresh, wizard, "scroll", 3); statusOf(err) != http.StatusUnprocessableEntity {
		t.Errorf("an unknown slot, got %v", err)
	}
}

func TestRefundAndRest(t *testing.T) {
	used := PlayState{SlotsUsed: []int16{2, 1, 1}, PactSlotsUsed: 1}
	if got := refund(used, SlotSpell, 2); !slices.Equal(got.SlotsUsed, []int16{2, 0, 1}) || used.SlotsUsed[1] != 1 {
		t.Errorf("a cancelled 2nd-level cast gives its slot back, and only in the copy: %v", got.SlotsUsed)
	}
	if got := refund(used, SlotSpell, 5); !slices.Equal(got.SlotsUsed, used.SlotsUsed) {
		t.Errorf("none used at that level: nothing to give back: %v", got.SlotsUsed)
	}
	if got := refund(used, SlotPact, 3); got.PactSlotsUsed != 0 {
		t.Errorf("a pact slot back: %d", got.PactSlotsUsed)
	}
	if got := refund(PlayState{SlotsUsed: []int16{0, 0, 1}}, SlotSpell, 3); len(got.SlotsUsed) != 0 {
		t.Errorf("the last slot back reads as none used: %v", got.SlotsUsed)
	}
	if got := refund(PlayState{}, SlotPact, 3); got.PactSlotsUsed != 0 {
		t.Errorf("never below none: %d", got.PactSlotsUsed)
	}
	if got := refund(used, SlotNone, 3); !slices.Equal(got.SlotsUsed, used.SlotsUsed) || got.PactSlotsUsed != 1 {
		t.Errorf("a cast without a slot gives nothing back: %+v", got)
	}

	if got := rested(used, RestShort); got.PactSlotsUsed != 0 || !slices.Equal(got.SlotsUsed, used.SlotsUsed) {
		t.Errorf("a short rest gives back the pact slots only: %+v", got)
	}
	if got := rested(used, RestLong); got.PactSlotsUsed != 0 || len(got.SlotsUsed) != 0 {
		t.Errorf("a long rest gives back every slot: %+v", got)
	}
}

func TestOrdinal(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 9: "9th"} {
		if got := ordinal(n); got != want {
			t.Errorf("ordinal(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestCastWithoutSlotSetting(t *testing.T) {
	if got := defaultTableSettings().CastWithoutSlot; got != CastWithoutSlotPlayers {
		t.Errorf("players and DMs cast without a slot by default, got %q", got)
	}
	if got := parseTableSettings([]byte(`{"cast_without_slot":"dms"}`)).CastWithoutSlot; got != CastWithoutSlotDMs {
		t.Errorf("stored dms: %q", got)
	}
	if got := parseTableSettings([]byte(`{"cast_without_slot":"nobody"}`)).CastWithoutSlot; got != CastWithoutSlotPlayers {
		t.Errorf("an unknown stored value falls back to the default: %q", got)
	}
	raw, _ := json.Marshal("dms")
	next, err := fields{"cast_without_slot": raw}.tableSettings(defaultTableSettings())
	if err != nil || next.CastWithoutSlot != CastWithoutSlotDMs || next.SpellAreas != SpellAreasDMs {
		t.Errorf("a PATCH changes only what it sends: %+v %v", next, err)
	}
	raw, _ = json.Marshal("nobody")
	if _, err := (fields{"cast_without_slot": raw}).tableSettings(defaultTableSettings()); statusOf(err) != http.StatusUnprocessableEntity {
		t.Errorf("an unknown value is refused, got %v", err)
	}
}

func TestSlotsSeenWithHitPoints(t *testing.T) {
	owner := viewerFor(playerID, access.Player, ptr(tavern), nil) // plays ezmerelda
	other := viewerFor(otherID, access.Player, ptr(tavern), nil)
	used := PlayState{Current: i32(10), Max: i32(20), SlotsUsed: []int16{1, 2}, PactSlotsUsed: 1}
	if h := used.view(owner.sightOf(ptr(ezmerelda), nil)); !slices.Equal(h.SlotsUsed, used.SlotsUsed) ||
		h.PactSlotsUsed == nil || *h.PactSlotsUsed != 1 {
		t.Errorf("her player sees her slots: %+v", h)
	}
	if h := used.view(other.sightOf(ptr(ezmerelda), nil)); h.SlotsUsed != nil || h.PactSlotsUsed != nil {
		t.Errorf("another player doesn't: %+v", h)
	}
}
