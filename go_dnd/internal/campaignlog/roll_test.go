package campaignlog

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

func TestNatural20(t *testing.T) {
	one, zero := 1, 0
	three := 3
	for _, c := range []struct {
		name  string
		terms dice.Expression
		want  bool
	}{
		{"a 20", dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{20}}, {Sign: 1, Value: &three}}, true},
		{"a 19 and 3", dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{19}}, {Sign: 1, Value: &three}}, false},
		{"advantage keeping the 20", dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{4, 20}, Kept: &one}}, true},
		{"disadvantage dropping the 20", dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{20, 4}, Kept: &one}}, false},
		{"advantage, the first", dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{20, 20}, Kept: &zero}}, true},
		{"no d20", dice.Expression{{Sign: 1, Count: 2, Sides: 6, Rolls: []int{6, 6}}}, false},
	} {
		if got := natural20(c.terms); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The UI reads these keys (campaign-log.model.ts, LogRollPayload).
func TestSheetRollPayloadKeys(t *testing.T) {
	parent := uuid.New()
	raw, err := json.Marshal(RollPayload{Source: RollSourceSheet, Kind: sheetroll.KindDamage, Purpose: "Longsword damage",
		Terms: dice.Expression{}, Sheet: &SheetSource{CharacterID: uuid.New(), Attack: "Longsword", Grip: "two_handed"},
		Damage: &sheetroll.DamageOffer{Attack: "Longsword", Versatile: true}, ParentEntryID: &parent, Critical: true})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"source", "kind", "purpose", "sheet", "damage", "parent_entry_id", "critical"} {
		if _, ok := got[key]; !ok {
			t.Errorf("no %q in %s", key, raw)
		}
	}
	if _, ok := got["damage_entry_id"]; ok {
		t.Errorf("damage_entry_id before any damage roll: %s", raw)
	}
	sheet := got["sheet"].(map[string]any)
	if sheet["attack"] != "Longsword" || sheet["grip"] != "two_handed" {
		t.Errorf("sheet %v", sheet)
	}
}
