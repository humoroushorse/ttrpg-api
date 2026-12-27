package tabletop

import (
	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/playlog"
)

// rollDice is dice.roll with no campaign: the table's roll, its @STR to @CHA and @PB from the character's sheet,
// written to the character's own log as it. There's no audience: whoever may see the sheet sees its log. A
// command_id sent again gets the first roll's entry.
func (s solo) rollDice() (playlog.Entry, error) {
	asked, err := s.f.diceRoll()
	if err != nil {
		return playlog.Entry{}, err
	}
	var commandID *uuid.UUID
	if _, err := s.f.decode("command_id", &commandID, true); err != nil {
		return playlog.Entry{}, err
	}
	expression, err := resolveRefs(s.ctx, s.stats, asked.expression, &s.characterID)
	if err != nil {
		return playlog.Entry{}, err
	}
	rolled, total, err := dice.Roll(expression, asked.mode, rollDie)
	if err != nil {
		return playlog.Entry{}, diceError(err)
	}
	return playlog.WriteOwnRoll(s.ctx, s.q.Conn(), s.characterID, s.userID,
		playlog.RollBody(asked.title(), rolled, total), asked.payload(rolled, total), commandID)
}
