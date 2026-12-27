package access

import (
	"testing"

	"github.com/google/uuid"
)

func TestCharacterPlay(t *testing.T) {
	for raw, want := range map[string]string{
		`{"dice": "players"}`: DicePlayers,
		`{"dice": "app"}`:     DiceApp,
		`{}`:                  DiceApp,
		`{"dice": "dice"}`:    DiceApp,
		``:                    DiceApp,
		`null`:                DiceApp,
	} {
		if got := CharacterPlay([]byte(raw)).Dice; got != want {
			t.Errorf("CharacterPlay(%s).Dice = %s, want %s", raw, got, want)
		}
	}
}

// Who rolls: the campaign's setting in a campaign, the character's own without one.
func TestCharacterDice(t *testing.T) {
	character, owner, campaign := uuid.New(), uuid.New(), uuid.New()
	own := []byte(`{"dice": "players"}`)
	alone := CharacterFrom(character, owner, owner, false, nil, nil, nil, nil).WithPlay(own)
	if alone.Dice() != DicePlayers {
		t.Errorf("with no campaign: %s, want its own players", alone.Dice())
	}
	inCampaign := CharacterFrom(character, owner, owner, false, &campaign, &owner, role(DM),
		[]byte(`{"play": {"dice": "app"}}`)).WithPlay(own)
	if inCampaign.Dice() != DiceApp {
		t.Errorf("in a campaign: %s, want the campaign's app", inCampaign.Dice())
	}
}
