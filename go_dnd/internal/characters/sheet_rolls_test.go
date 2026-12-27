package characters

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/sheet"
	"github.com/humoroushorse/go_dnd/internal/tabletop"
)

// A Bardic Inspiration die from its bard counts; one from a giver whose sheet won't load, or from the character
// itself, gives nothing.
func TestGivenFor(t *testing.T) {
	characterID, bard, lostBard := uuid.New(), uuid.New(), uuid.New()
	givenBy := func(_ context.Context, id uuid.UUID) ([]sheet.GivenBonus, error) {
		if id == lostBard {
			return nil, errors.New("no such character")
		}
		return []sheet.GivenBonus{{Feature: "Bardic Inspiration", Die: "1d6", On: []string{"ability_check"},
			Limit: "once"}}, nil
	}
	effect := func(source uuid.UUID) tabletop.Effect {
		return tabletop.Effect{ID: uuid.New(), Name: "Bardic Inspiration", SourceCharacterID: &source}
	}
	effects := []tabletop.Effect{effect(bard), effect(lostBard), effect(characterID)}
	given := givenFor(context.Background(), characterID, effects, givenBy)
	if got := given[effects[0].ID]; len(got) != 1 || got[0].Die != "1d6" {
		t.Errorf("the bard's: %+v", got)
	}
	if len(given[effects[1].ID]) != 0 || len(given[effects[2].ID]) != 0 {
		t.Errorf("the lost bard's or its own: %+v", given)
	}
}
