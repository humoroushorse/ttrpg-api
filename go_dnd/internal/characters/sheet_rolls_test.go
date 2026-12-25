package characters

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// What effects add to rolls: one Bless from two casters, a condition's mode, a Bardic Inspiration die from its bard,
// and nothing from a giver whose sheet won't load.
func TestEffectsSituation(t *testing.T) {
	characterID, bard, lostBard, bless := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	spells := map[uuid.UUID][]sheet.Effect{bless: {{Type: "roll_bonus", Die: "1d4", On: []string{"attack", "saving_throw"}}}}
	conditions := map[string][]sheet.Effect{"poisoned": {{Type: "roll_modifier", Mod: "disadvantage",
		On: []string{"attack", "ability_check"}}}}
	givenBy := func(_ context.Context, id uuid.UUID) ([]sheet.GivenBonus, error) {
		if id == lostBard {
			return nil, errors.New("no such character")
		}
		return []sheet.GivenBonus{{Feature: "Bardic Inspiration", Die: "1d6", On: []string{"ability_check"},
			Limit: "once"}}, nil
	}
	effect := func(name string, change func(*tabletop.Effect)) tabletop.Effect {
		e := tabletop.Effect{ID: uuid.New(), Name: name}
		change(&e)
		return e
	}
	effects := []tabletop.Effect{
		effect("Bless", func(e *tabletop.Effect) { e.SpellID = &bless }),
		effect("Bless", func(e *tabletop.Effect) { e.SpellID = &bless }),
		effect("Poisoned", func(e *tabletop.Effect) { e.Kind, e.Condition = tabletop.EffectCondition, "poisoned" }),
		effect("Bardic Inspiration", func(e *tabletop.Effect) { e.SourceCharacterID = &bard }),
		effect("Bardic Inspiration", func(e *tabletop.Effect) { e.SourceCharacterID = &lostBard }),
	}
	bonuses, modes := effectsSituation(context.Background(), characterID, effects, spells, conditions, givenBy)
	var labels []string
	for _, b := range bonuses {
		labels = append(labels, b.Label+" "+b.Die+" "+b.Apply)
	}
	want := []string{"Bless 1d4 always", "Bardic Inspiration 1d6 offered"}
	if !slices.Equal(labels, want) {
		t.Errorf("bonuses %v, want %v", labels, want)
	}
	if !bonuses[1].Once || bonuses[1].EffectID == nil || *bonuses[1].EffectID != effects[3].ID {
		t.Errorf("the bard's die is spent with its own effect: %+v", bonuses[1])
	}
	if len(modes) != 1 || modes[0].Key != "condition:poisoned" || modes[0].Mode != "disadvantage" {
		t.Errorf("modes %+v, want Poisoned's disadvantage", modes)
	}
}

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
