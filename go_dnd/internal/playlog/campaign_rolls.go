package playlog

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/playlog"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// InitiativeRoller puts a character's initiative rolled from its sheet page into the fight waiting for it (its
// token's combatant in the campaign's running fight, not rolled yet), as the fight's own roll does, in the roll's
// transaction. A nil entry: no fight waits for it. The returned function sends the fight's events and the entry once
// it commits. With entered, the player's total rolled with real dice (the caller has checked the campaign allows it).
// The table is one; main hands it over (playlog can't import it).
type InitiativeRoller interface {
	SheetInitiative(ctx context.Context, tx pgx.Tx, who access.Campaign, characterID, userID uuid.UUID, mode string,
		entered *Entered, opID *uuid.UUID) (*Entry, func(context.Context), error)
}

// SetInitiativeRoller hands the log the table's initiative roll. Call it at startup.
func (h *LogRoutes) SetInitiativeRoller(r InitiativeRoller) { h.initiative = r }

// rollInCampaign rolls from a character's sheet into the campaign's log, and sends what it wrote after the commit.
// Initiative goes to the fight waiting for it first; with none, it's a card like any other roll.
func (h *LogRoutes) rollInCampaign(ctx context.Context, campaignID uuid.UUID, body sheetRollBody, opID *uuid.UUID) (
	Entry, error) {
	var out Entry
	var updated *Entry
	var written bool
	var send func(context.Context)
	err := h.write(ctx, campaignID, access.UseLog, func(tx pgx.Tx, q *db.Queries, who access.Campaign, userID uuid.UUID) error {
		if opID != nil {
			row, err := q.LogEntryByOp(ctx, db.LogEntryByOpParams{OpID: *opID, CampaignID: campaignID})
			if err == nil { // sent again: answer with what the first send wrote
				out = entryView(row)
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		in := SheetRoll{CampaignID: campaignID, UserID: userID, DM: who.Role == access.DM,
			CharacterID: body.CharacterID, Mode: body.Mode, Request: body.request(), ParentEntryID: body.ParentEntryID,
			OpID: opID, Entered: body.Entered, Dice: who.Play.Dice}
		if err := AllowEntered(in.Entered, in.Dice, true); err != nil {
			return err
		}
		if body.Kind == sheetroll.KindInitiative && body.ParentEntryID == nil && body.CharacterID != nil {
			entry, sendFight, err := h.fightInitiative(ctx, tx, who, in)
			if err != nil || entry != nil {
				if entry != nil {
					out, send = *entry, sendFight
				}
				return err
			}
		}
		result, err := RollFromSheet(ctx, tx, h.rolls, rollDie, in)
		if err != nil {
			return err
		}
		out, updated, written = result.Entry, result.Updated, true
		if len(result.Spent) == 0 {
			return nil
		}
		if h.spender == nil {
			return errors.New("playlog: no effect spender (SetEffectSpender wasn't called)")
		}
		send, err = h.spender.SpendEffects(ctx, tx, who, result.CharacterID, result.Spent, userID)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	if written {
		h.publisher.Added(ctx, out)
		if updated != nil {
			h.publisher.Updated(ctx, *updated)
		}
	}
	if send != nil {
		send(ctx)
	}
	return out, nil
}

// fightInitiative is the sheet's initiative roll as the fight's (InitiativeRoller), for whoever may roll for the
// character from its sheet: its owner, or the campaign's DMs. Nil when no fight waits for it.
func (h *LogRoutes) fightInitiative(ctx context.Context, tx pgx.Tx, who access.Campaign, in SheetRoll) (*Entry,
	func(context.Context), error) {
	if h.initiative == nil { // no table (tests): a card
		return nil, nil, nil
	}
	if _, err := rollerFor(ctx, tx, in, *in.CharacterID); err != nil {
		return nil, nil, err
	}
	return h.initiative.SheetInitiative(ctx, tx, who, *in.CharacterID, in.UserID, in.Mode, in.Entered, in.OpID)
}
