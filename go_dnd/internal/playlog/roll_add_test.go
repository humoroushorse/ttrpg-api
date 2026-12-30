package playlog

import (
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

func TestAddDie(t *testing.T) {
	effect := uuid.New()
	bardic := sheetroll.Bonus{Key: "effect:" + effect.String(), Label: "Bardic Inspiration", Die: "1d6",
		On: []string{"ability_check"}, Apply: sheetroll.ApplyOffered, Once: true, EffectID: &effect}
	two := 2
	rolled := func() RollPayload {
		return RollPayload{Source: RollSourceSheet, Kind: sheetroll.KindCheck, Purpose: "Wisdom check",
			Terms: dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{9}}, {Sign: 1, Value: &two}}, Total: 11,
			Optional: []sheetroll.Bonus{bardic}}
	}
	four := func(int) int { return 4 }

	payload := rolled()
	spent, err := addDie(&payload, []sheetroll.Bonus{bardic}, bardic.Key, four)
	if err != nil {
		t.Fatal(err)
	}
	if payload.Total != 15 || len(payload.Terms) != 3 || len(payload.Optional) != 0 ||
		len(payload.Added) != 1 || payload.Added[0] != "Bardic Inspiration" {
		t.Errorf("added: %+v", payload)
	}
	if len(spent) != 1 || spent[0] != effect {
		t.Errorf("spent %v, want the bard's die", spent)
	}
	if _, err := addDie(&payload, []sheetroll.Bonus{bardic}, bardic.Key, four); err == nil {
		t.Error("added twice")
	}
	gone := rolled()
	if _, err := addDie(&gone, nil, bardic.Key, four); err == nil || gone.Total != 11 {
		t.Errorf("a die the character no longer has: %v, total %d", err, gone.Total)
	}
}
