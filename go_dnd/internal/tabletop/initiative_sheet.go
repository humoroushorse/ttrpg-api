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

// enterInitiative is an initiative rolled with real dice (playlog.Entered): the combatant's initiative is the total
// told, checked against what its roll can come to (a character's from its sheet, a marker's d20 and the DM's bonus),
// and its d20 the natural 20 or 1 when told (else unknown). The card is the entered roll's.
func (c *command) enterInitiative(f *fight, cb *db.DndVttCombatant, tok TokenRecord, mode string,
	entered playlog.Entered) error {
	built := sheetroll.Built{Mode: mode, Expression: dice.Expression{{Sign: 1, Count: 1, Sides: 20}}}
	if cb.InitiativeBonus != 0 {
		built.Expression = append(built.Expression, numberTerm(int(cb.InitiativeBonus), "Initiative"))
	}
	if tok.CharacterID != nil && c.rolls != nil {
		var err error
		built, err = c.rolls(c.ctx, c.scene.CampaignID, *tok.CharacterID,
			sheetroll.Request{Kind: sheetroll.KindInitiative, Mode: mode, DM: c.viewer.DM()})
		if err != nil {
			return err
		}
	}
	payload := playlog.RollPayload{Roll: RollInitiative, Purpose: "Initiative", ModeReasons: built.ModeReasons}
	if err := playlog.Enter(&payload, sheetroll.KindInitiative, built.Expression, built.Mode, false, entered); err != nil {
		return err
	}
	// the bonus is the sheet's numbers after the d20; a die in it (none today) counts as nothing
	bonus := 0
	for _, t := range built.Expression[1:] {
		if t.Value != nil {
			bonus += t.Sign * *t.Value
		}
	}
	total := int32(min(max(payload.Total, -100), 100))
	cb.Initiative, cb.InitiativeBonus, cb.Roll = &total, clampInitiativeBonus(bonus), nil
	if payload.Natural != 0 {
		natural := int32(payload.Natural)
		cb.Roll = &natural
	}
	if c.q == nil {
		return nil
	}
	audience, err := c.rollAudience(tok.CharacterID == nil, c.userID)
	if err != nil {
		return err
	}
	id := f.encounter.ID
	return c.writeLog(playlog.Draft{Kind: playlog.KindRolls, EncounterID: &id, Audience: audience,
		CharacterID: tok.CharacterID, Speaker: logName(tok, true), Body: playlog.EnteredBody("Initiative", payload),
		Payload: payload})
}

// SheetInitiative is a character's initiative rolled from its sheet page into the fight waiting for it: its token's
// combatant in the campaign's running fight, not rolled yet. It's initiative.roll for that combatant, the same roll,
// order, events and card, in the roll's transaction (playlog.InitiativeRoller); the caller has checked the roller
// may roll for the character, and with entered that the campaign's players roll their own. A nil entry: no fight
// waits for it, or the DM's curtain keeps the caller from the table. The returned function sends the events and the
// entry once it commits.
func (t *Table) SheetInitiative(ctx context.Context, tx pgx.Tx, who access.Campaign, characterID, userID uuid.UUID,
	mode string, entered *playlog.Entered, opID *uuid.UUID) (*playlog.Entry, func(context.Context), error) {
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
	tok := f.tokens[f.combatants[i].TokenID]
	if entered != nil {
		err = c.enterInitiative(f, &f.combatants[i], tok, mode, *entered)
	} else {
		err = c.roll(f, &f.combatants[i], tok, mode)
	}
	if err != nil {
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
