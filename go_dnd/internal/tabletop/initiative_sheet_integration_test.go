//go:build integration

// The sheet's initiative roll into the fight waiting for it, against a real database (see solo_integration_test.go).
package tabletop

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func TestSheetInitiative(t *testing.T) {
	pool := soloDatabase(t)
	ctx := context.Background()
	userID, characterID, campaignID := uuid.New(), uuid.New(), uuid.New()
	sceneID, tokenID, markerID := uuid.New(), uuid.New(), uuid.New()
	encounterID, combatantID, markerCombatantID := uuid.New(), uuid.New(), uuid.New()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO dnd."user" (id, keycloak_id, username) VALUES ($1, gen_random_uuid(), 'dm')`, []any{userID}},
		{`INSERT INTO dnd."character" (id, owner_id, name) VALUES ($1, $2, 'Quick')`, []any{characterID, userID}},
		{`INSERT INTO dnd.campaign (id, owner_id, name) VALUES ($1, $2, 'Fight')`, []any{campaignID, userID}},
		{`INSERT INTO dnd.campaign_character (campaign_id, character_id) VALUES ($1, $2)`, []any{campaignID, characterID}},
		{`INSERT INTO dnd_vtt.scene (id, campaign_id, name, width_cells, height_cells, cell_px)
			VALUES ($1, $2, 'Hall', 10, 10, 50)`, []any{sceneID, campaignID}},
		{`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, character_id, x, y)
			VALUES ($1, $2, $3, 'character', $4, 1, 1)`, []any{tokenID, campaignID, sceneID, characterID}},
		{`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, name, x, y)
			VALUES ($1, $2, $3, 'marker', 'Goblin', 2, 2)`, []any{markerID, campaignID, sceneID}},
		{`INSERT INTO dnd_vtt.encounter (id, campaign_id, scene_id) VALUES ($1, $2, $3)`,
			[]any{encounterID, campaignID, sceneID}},
		{`INSERT INTO dnd_vtt.combatant (id, encounter_id, token_id, initiative, roll, sort) VALUES ($1, $2, $3, 12, 12, 0)`,
			[]any{markerCombatantID, encounterID, markerID}},
		{`INSERT INTO dnd_vtt.combatant (id, encounter_id, token_id, sort) VALUES ($1, $2, $3, 1)`,
			[]any{combatantID, encounterID, tokenID}},
	} {
		if _, err := pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	table := NewTable(nil)
	table.SetCharacterStats(func(context.Context, uuid.UUID) (CharacterStats, error) {
		return CharacterStats{MaxHP: 10, Initiative: 3}, nil
	})
	who := access.CampaignFrom(campaignID, userID, userID, nil, nil)
	roll := func(opID *uuid.UUID) *playlog.Entry {
		t.Helper()
		var entry *playlog.Entry
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var err error
			entry, _, err = table.SheetInitiative(ctx, tx, who, characterID, userID, RollNormal, opID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return entry
	}

	opID := uuid.New()
	entry := roll(&opID)
	if entry == nil {
		t.Fatal("no entry: the fight waiting for it didn't get its initiative")
	}
	var payload playlog.RollPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil || payload.Roll != RollInitiative ||
		entry.EncounterID == nil || *entry.EncounterID != encounterID {
		t.Errorf("the initiative entry: %+v (%v)", entry, err)
	}
	rows, err := db.New(pool).Combatants(ctx, db.CombatantsParams{UserID: uuid.Nil, EncounterID: encounterID})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID != combatantID {
			continue
		}
		if row.Initiative == nil || row.Roll == nil || *row.Initiative != *row.Roll+3 || payload.Total != int(*row.Initiative) {
			t.Errorf("the combatant: initiative %v, roll %v; the card's total %d", row.Initiative, row.Roll, payload.Total)
		}
	}
	// the order saved: the higher initiative first (a tie goes by the rules' tiebreak)
	place := 0
	if payload.Total < 12 {
		place = 1
	}
	if payload.Total != 12 && (len(rows) != 2 || rows[place].ID != combatantID) {
		t.Errorf("the order after a total of %d: %v", payload.Total, rows)
	}
	var logged int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM dnd.play_log WHERE op_id = $1`, opID).Scan(&logged); err != nil ||
		logged != 1 {
		t.Errorf("the entry under its Op-Id: %d (%v)", logged, err)
	}
	if again := roll(nil); again != nil {
		t.Errorf("rolled twice: %+v", again)
	}
}
