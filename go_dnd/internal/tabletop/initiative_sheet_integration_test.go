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
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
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
		{`INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'dm', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{userID}},
		{`INSERT INTO dnd."character" (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Quick', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{characterID, userID}},
		{`INSERT INTO dnd.campaign (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Fight', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{campaignID, userID}},
		{`INSERT INTO dnd.campaign_character (campaign_id, character_id, created_by, updated_by) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{campaignID, characterID}},
		{`INSERT INTO dnd_vtt.scene (id, campaign_id, name, width_cells, height_cells, cell_px, created_by, updated_by)
			VALUES ($1, $2, 'Hall', 10, 10, 50, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{sceneID, campaignID}},
		{`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, character_id, x, y, created_by, updated_by)
			VALUES ($1, $2, $3, 'character', $4, 1, 1, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{tokenID, campaignID, sceneID, characterID}},
		{`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, name, x, y, created_by, updated_by)
			VALUES ($1, $2, $3, 'marker', 'Goblin', 2, 2, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{markerID, campaignID, sceneID}},
		{`INSERT INTO dnd_vtt.encounter (id, campaign_id, scene_id, created_by, updated_by) VALUES ($1, $2, $3, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
			[]any{encounterID, campaignID, sceneID}},
		{`INSERT INTO dnd_vtt.combatant (id, encounter_id, token_id, initiative, roll, sort, created_by, updated_by) VALUES ($1, $2, $3, 12, 12, 0, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
			[]any{markerCombatantID, encounterID, markerID}},
		{`INSERT INTO dnd_vtt.combatant (id, encounter_id, token_id, sort, created_by, updated_by) VALUES ($1, $2, $3, 1, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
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
			entry, _, err = table.SheetInitiative(ctx, tx, who, characterID, userID, RollNormal, nil, opID)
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

// The sheet's initiative rolled with real dice: the total told is the combatant's initiative, its natural 20 its d20.
func TestSheetInitiativeEntered(t *testing.T) {
	pool := soloDatabase(t)
	ctx := context.Background()
	userID, characterID, campaignID := uuid.New(), uuid.New(), uuid.New()
	sceneID, tokenID, encounterID, combatantID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'dm', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{userID}},
		{`INSERT INTO dnd."character" (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Steady', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{characterID, userID}},
		{`INSERT INTO dnd.campaign (id, owner_id, name, settings, created_by, updated_by) VALUES ($1, $2, 'Table', '{"play": {"dice": "players"}}', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
			[]any{campaignID, userID}},
		{`INSERT INTO dnd.campaign_character (campaign_id, character_id, created_by, updated_by) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{campaignID, characterID}},
		{`INSERT INTO dnd_vtt.scene (id, campaign_id, name, width_cells, height_cells, cell_px, created_by, updated_by)
			VALUES ($1, $2, 'Hall', 10, 10, 50, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{sceneID, campaignID}},
		{`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, character_id, x, y, created_by, updated_by)
			VALUES ($1, $2, $3, 'character', $4, 1, 1, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{tokenID, campaignID, sceneID, characterID}},
		{`INSERT INTO dnd_vtt.encounter (id, campaign_id, scene_id, created_by, updated_by) VALUES ($1, $2, $3, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
			[]any{encounterID, campaignID, sceneID}},
		{`INSERT INTO dnd_vtt.combatant (id, encounter_id, token_id, sort, created_by, updated_by) VALUES ($1, $2, $3, 0, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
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
	three := 3
	table.SetSheetRolls(func(_ context.Context, _, _ uuid.UUID, r sheetroll.Request) (sheetroll.Built, error) {
		return sheetroll.Built{Purpose: "Initiative", Mode: r.Mode,
			Expression: dice.Expression{{Sign: 1, Count: 1, Sides: 20}, {Sign: 1, Value: &three, Label: "DEX"}}}, nil
	})
	who := access.CampaignFrom(campaignID, userID, userID, nil, []byte(`{"play": {"dice": "players"}}`))
	enter := func(entered playlog.Entered) (*playlog.Entry, error) {
		var entry *playlog.Entry
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var err error
			entry, _, err = table.SheetInitiative(ctx, tx, who, characterID, userID, RollNormal, &entered, nil)
			return err
		})
		return entry, err
	}
	thirty, twentyThree := 30, 23
	if _, err := enter(playlog.Entered{Total: &thirty}); err == nil {
		t.Error("30 for 1d20 + 3: want a 422")
	}
	entry, err := enter(playlog.Entered{Total: &twentyThree, Natural: 20})
	if err != nil || entry == nil {
		t.Fatalf("the entered initiative: %v %v", entry, err)
	}
	var payload playlog.RollPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil || payload.Origin != playlog.OriginEntered ||
		payload.Roll != RollInitiative || payload.Total != 23 || payload.Natural != 20 {
		t.Errorf("the entered initiative's card: %+v (%v)", payload, err)
	}
	rows, err := db.New(pool).Combatants(ctx, db.CombatantsParams{UserID: uuid.Nil, EncounterID: encounterID})
	if err != nil || len(rows) != 1 {
		t.Fatalf("the combatants: %v (%v)", rows, err)
	}
	if row := rows[0]; row.Initiative == nil || *row.Initiative != 23 || row.Roll == nil || *row.Roll != 20 ||
		row.InitiativeBonus != 3 {
		t.Errorf("the combatant: initiative %v, roll %v, bonus %d", row.Initiative, row.Roll, row.InitiativeBonus)
	}
}
