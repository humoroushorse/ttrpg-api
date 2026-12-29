package sheet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// What a bard gives others is keyed by its feature's slot, which effects carry; the name is for showing.
func TestGivesFeatureKey(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(fixturesDir, "bard.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	snap := f.Snapshot
	for i, feature := range snap.Class.Features {
		if feature.Name == "Bardic Inspiration" {
			snap.Class.Features[i].Effects = append(feature.Effects, Effect{Type: "roll_bonus", Holder: "others",
				Die: "1d6", On: []string{"ability_check"}, Limit: "once"})
		}
	}
	gives := Compute(snap).Gives
	if len(gives) != 1 || gives[0].Feature != "class:bard:bardic-inspiration" || gives[0].Name != "Bardic Inspiration" ||
		gives[0].Die != "1d6" {
		t.Errorf("gives %+v", gives)
	}
}
