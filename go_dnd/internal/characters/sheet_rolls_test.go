package characters

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// A Bardic Inspiration die from its bard counts, matched by the feature's key; a typed name alone, a giver whose
// sheet won't load, or the character itself gives nothing.
func TestGivenFor(t *testing.T) {
	characterID, bard, lostBard := uuid.New(), uuid.New(), uuid.New()
	const inspiration = "class:bard:bardic-inspiration"
	givenBy := func(_ context.Context, id uuid.UUID) ([]sheet.GivenBonus, error) {
		if id == lostBard {
			return nil, errors.New("no such character")
		}
		return []sheet.GivenBonus{{Feature: inspiration, Name: "Bardic Inspiration", Die: "1d6",
			On: []string{"ability_check"}, Limit: "once"}}, nil
	}
	effect := func(source uuid.UUID, feature string) tabletop.Effect {
		return tabletop.Effect{ID: uuid.New(), Name: "Bardic Inspiration", Kind: tabletop.EffectCustom,
			Feature: feature, SourceCharacterID: &source}
	}
	effects := []tabletop.Effect{effect(bard, inspiration), effect(bard, ""), effect(lostBard, inspiration),
		effect(characterID, inspiration), effect(bard, "class:bard:song-of-rest")}
	given := givenFor(context.Background(), characterID, effects, givenBy)
	if got := given[effects[0].ID]; len(got) != 1 || got[0].Die != "1d6" {
		t.Errorf("the bard's: %+v", got)
	}
	for i, e := range effects[1:] {
		if len(given[e.ID]) != 0 {
			t.Errorf("effect %d (typed name, lost bard, its own, another feature) gave %+v", i+1, given[e.ID])
		}
	}
}
