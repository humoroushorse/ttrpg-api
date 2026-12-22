package campaignlog

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	db "github.com/humoroushorse/go_dnd/internal/repository/campaignlog"
)

// What other packages read for the entries they write about play.

// Character is a character's name, and its owner: whose rolls for it they are. A character gone is "Someone".
func Character(ctx context.Context, tx db.DBTX, id uuid.UUID) (string, *uuid.UUID, error) {
	row, err := db.New(tx).CharacterSpeaker(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "Someone", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	return row.Name, &row.OwnerID, nil
}

// DiceRolls are the newest dice panel rolls the viewer may see.
func DiceRolls(ctx context.Context, tx db.DBTX, campaignID, viewerID uuid.UUID, dm bool, limit int) ([]Entry, error) {
	rows, err := db.New(tx).DiceRollEntries(ctx, db.DiceRollEntriesParams{CampaignID: campaignID, Dm: dm,
		ViewerID: viewerID, PageSize: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]Entry, len(rows))
	for i, row := range rows {
		out[i] = entryView(row)
	}
	return out, nil
}

// EndEncounter deletes a fight's entries and says how many spells were cast in it, for its summary.
func EndEncounter(ctx context.Context, tx db.DBTX, encounterID uuid.UUID) (spells int, removed int64, err error) {
	q := db.New(tx)
	count, err := q.EncounterSpellsCast(ctx, encounterID)
	if err != nil {
		return 0, 0, err
	}
	removed, err = q.DeleteEncounterLog(ctx, encounterID)
	return int(count), removed, err
}
