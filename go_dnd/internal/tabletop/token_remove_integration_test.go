//go:build integration

package tabletop

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// Only while the table lets players place their own, and not in a fight.
func TestPlayerRemovesOwnCharacter(t *testing.T) {
	pool := soloDatabase(t)
	ctx := context.Background()
	character, player, _, _ := soloCharacter(t, pool)
	dm, campaignID, sceneID, tokenID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'dm', $1, $1)`, dm)
	exec(`INSERT INTO dnd.campaign (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Arrivals', $2, $2)`, campaignID, dm)
	exec(`INSERT INTO dnd.campaign_member (campaign_id, user_id, created_by, updated_by) VALUES ($1, $2, $3, $3)`,
		campaignID, player, dm)
	exec(`INSERT INTO dnd.campaign_character (campaign_id, character_id, created_by, updated_by) VALUES ($1, $2, $3, $3)`,
		campaignID, character, player)
	exec(`INSERT INTO dnd_vtt.campaign_state (campaign_id, created_by, updated_by) VALUES ($1, $2, $2)`, campaignID, dm)
	exec(`INSERT INTO dnd_vtt.scene (id, campaign_id, name, width_cells, height_cells, cell_px, created_by, updated_by)
		VALUES ($1, $2, 'Gate', 10, 10, 50, $3, $3)`, sceneID, campaignID, dm)
	exec(`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, character_id, name, x, y, created_by, updated_by)
		VALUES ($1, $2, $3, 'character', $4, 'Solo', 2, 2, $5, $5)`, tokenID, campaignID, sceneID, character, dm)
	remove := func() error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			q := db.New(&logTx{Tx: tx})
			who, err := require(ctx, q, campaignID, player, access.ViewTable)
			if err != nil {
				return err
			}
			st, err := lock(ctx, q, campaignID, player)
			if err != nil {
				return err
			}
			scene, err := q.Scene(ctx, sceneID)
			if err != nil {
				return err
			}
			c, err := newCommand(ctx, q, who, st, scene, player, nil, fieldsOf(t, map[string]any{"token_id": tokenID}), nil)
			if err != nil {
				return err
			}
			_, err = c.remove()
			return err
		})
	}
	if err := remove(); err == nil {
		t.Fatal("placed by the DM: a player can't take it off")
	}
	exec(`UPDATE dnd_vtt.campaign_state SET settings = '{"arrival": "players"}' WHERE campaign_id = $1`, campaignID)
	encounterID := uuid.New()
	exec(`INSERT INTO dnd_vtt.encounter (id, campaign_id, scene_id, created_by, updated_by) VALUES ($1, $2, $3, $4, $4)`,
		encounterID, campaignID, sceneID, dm)
	exec(`INSERT INTO dnd_vtt.combatant (encounter_id, token_id, sort, created_by, updated_by) VALUES ($1, $2, 1, $3, $3)`,
		encounterID, tokenID, dm)
	if err := remove(); err == nil {
		t.Fatal("in a fight: a player can't take it off")
	}
	exec(`DELETE FROM dnd_vtt.combatant WHERE encounter_id = $1`, encounterID)
	exec(`DELETE FROM dnd_vtt.encounter WHERE id = $1`, encounterID)
	if err := remove(); err != nil {
		t.Fatalf("placed by their players: %v", err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM dnd_vtt.scene_token WHERE id = $1`, tokenID).Scan(&left); err != nil || left != 0 {
		t.Errorf("the token is still there: %d (%v)", left, err)
	}
}
