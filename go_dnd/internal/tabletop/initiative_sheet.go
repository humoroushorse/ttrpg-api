package tabletop

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// sheetInitiative is a character's initiative as its sheet rolls it: the bonus's terms after the d20 (rolled), their
// total, and the d20's mode with what's on the character (Poisoned, exhaustion, the sheet's own advantage) and why.
type sheetInitiative struct {
	terms   dice.Expression
	bonus   int32
	mode    string
	reasons []string
}

// initiativeFor builds the character's initiative from its sheet and situation. Without a sheet roll builder (the
// table's tests) it's the sheet's initiative bonus and the command's mode.
func (c *command) initiativeFor(characterID uuid.UUID, mode string) (sheetInitiative, error) {
	if c.rolls == nil {
		stats, err := c.sheetStats(characterID)
		if err != nil {
			return sheetInitiative{}, err
		}
		bonus := clampInitiativeBonus(stats.Initiative)
		var terms dice.Expression
		if bonus != 0 {
			terms = dice.Expression{numberTerm(int(bonus), "Initiative")}
		}
		return sheetInitiative{terms: terms, bonus: bonus, mode: mode}, nil
	}
	built, err := c.rolls(c.ctx, c.scene.CampaignID, characterID,
		sheetroll.Request{Kind: sheetroll.KindInitiative, Mode: mode, DM: c.viewer.DM()})
	if err != nil {
		return sheetInitiative{}, err
	}
	// the first term is the d20, which the fight rolls itself (or the table's dice did)
	rolled, total, err := dice.Roll(built.Expression[1:], dice.Normal, rollDie)
	if err != nil {
		return sheetInitiative{}, playlog.DiceError(err)
	}
	return sheetInitiative{terms: rolled, bonus: clampInitiativeBonus(total), mode: built.Mode,
		reasons: built.ModeReasons}, nil
}

func clampInitiativeBonus(n int) int32 { return int32(min(max(n, -50), 50)) }

// SheetInitiative is a character's initiative rolled from its sheet page into the fight waiting for it: its token's
// combatant in the campaign's running fight, not rolled yet. It's initiative.roll for that combatant, the same roll,
// order, events and card, in the roll's transaction (playlog.InitiativeRoller); the caller has checked the roller
// may roll for the character. A nil entry: no fight waits for it, or the DM's curtain keeps the caller from the
// table. The returned function sends the events and the entry once it commits.
func (t *Table) SheetInitiative(ctx context.Context, tx pgx.Tx, who access.Campaign, characterID, userID uuid.UUID,
	mode string, opID *uuid.UUID) (*playlog.Entry, func(context.Context), error) {
	book := &logTx{Tx: tx}
	q := db.New(book)
	st, err := lock(ctx, q, who.ID, userID)
	if err != nil {
		return nil, nil, err
	}
	waiting, err := q.WaitingCombatant(ctx, db.WaitingCombatantParams{CampaignID: who.ID, CharacterID: characterID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	scene, err := liveScene(ctx, q, who.ID, waiting.SceneID)
	if err != nil {
		return nil, nil, err
	}
	c, err := newCommand(ctx, q, who, st, scene, userID, nil, fields{}, t.stats)
	if err != nil {
		return nil, nil, err
	}
	// the table refuses a curtained player's initiative.roll
	if c.viewer.Curtained() {
		return nil, nil, nil
	}
	c.rolls, c.spells, c.logOpID = t.rolls, t.spells, opID
	f, err := c.loadFight()
	if err != nil {
		return nil, nil, err
	}
	i := -1
	if f != nil {
		i = f.index(waiting.CombatantID)
	}
	if i < 0 { // its token isn't shown
		return nil, nil, nil
	}
	before := f.slots()
	if err := c.rollWith(f, &f.combatants[i], f.tokens[f.combatants[i].TokenID], mode, nil); err != nil {
		return nil, nil, err
	}
	if err := c.writeCombatant(f, i); err != nil {
		return nil, nil, err
	}
	f.place(i)
	if err := c.saveOrder(f, before); err != nil {
		return nil, nil, err
	}
	e, err := c.encounterEvent(EncounterUpdated, c.updatedPayload(f, []uuid.UUID{waiting.CombatantID}, true))
	if err != nil {
		return nil, nil, err
	}
	if len(book.entries) == 0 {
		return nil, nil, errors.New("tabletop: the initiative roll wrote no log entry")
	}
	entry := book.entries[len(book.entries)-1]
	return &entry, func(ctx context.Context) {
		t.Publish(ctx, []Event{e})
		t.publishLog(ctx, who.ID, userID, book)
	}, nil
}
