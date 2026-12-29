package tabletop

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

// effect.add's feature: a custom effect's, with the source that gives it, shaped like a sheet slot.
func TestReadEffectFeature(t *testing.T) {
	bard := uuid.New()
	known := map[uuid.UUID]bool{bard: true}
	read := func(values map[string]any) (Effect, error) {
		f := fields{}
		for k, v := range values {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			f[k] = raw
		}
		return f.readEffect(false, uuid.New(), known)
	}
	e, err := read(map[string]any{"effect_kind": EffectCustom, "name": "Bardic Inspiration",
		"feature": "class:bard:bardic-inspiration", "source_character_id": bard})
	if err != nil || e.Feature != "class:bard:bardic-inspiration" {
		t.Errorf("a bard's die: %+v %v", e, err)
	}
	for name, values := range map[string]map[string]any{
		"no source": {"effect_kind": EffectCustom, "name": "Bardic Inspiration",
			"feature": "class:bard:bardic-inspiration"},
		"a condition": {"effect_kind": EffectCondition, "condition": "prone",
			"feature": "class:bard:bardic-inspiration", "source_character_id": bard},
		"a name, not a key": {"effect_kind": EffectCustom, "name": "Bardic Inspiration",
			"feature": "Bardic Inspiration", "source_character_id": bard},
	} {
		if _, err := read(values); err == nil {
			t.Errorf("%s: want a 422", name)
		}
	}
}
