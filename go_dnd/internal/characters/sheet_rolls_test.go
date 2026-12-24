package characters

import (
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// Guidance 2024: a skill picked applies to that skill's checks; none picked, it's offered on any check. Always on, it
// adds to every check and is never spent.
func TestEffectBonusGuidance(t *testing.T) {
	spellID := uuid.New()
	atom := sheet.Effect{Type: "roll_bonus", Die: "1d4", On: []string{"ability_check"}, Kind: "skill",
		Choice: &sheet.EffectChoice{Any: true, Count: 1}, Limit: "once"}
	cases := []struct {
		name   string
		effect tabletop.Effect
		apply  string
		on     []string
		once   bool
	}{
		{"skill picked", tabletop.Effect{Choice: "stealth"}, sheetroll.ApplyAlways, []string{"ability_check:stealth"}, true},
		{"none picked", tabletop.Effect{}, sheetroll.ApplyOffered, []string{"ability_check"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.effect.ID, c.effect.Name, c.effect.SpellID = uuid.New(), "Guidance", &spellID
			b, ok := effectBonus(c.effect, atom)
			if !ok {
				t.Fatal("no bonus")
			}
			if b.Apply != c.apply || len(b.On) != 1 || b.On[0] != c.on[0] || b.Once != c.once {
				t.Errorf("got apply %q on %v once %v, want %q %v %v", b.Apply, b.On, b.Once, c.apply, c.on, c.once)
			}
		})
	}

	t.Run("always on", func(t *testing.T) {
		b, ok := alwaysOnBonus(spellID, "Guidance", atom)
		if !ok || b.Apply != sheetroll.ApplyAlways || b.Once || !b.Kept || b.EffectID != nil ||
			b.Key != "always:"+spellID.String() || b.On[0] != "ability_check" {
			t.Errorf("got %+v", b)
		}
	})
}
