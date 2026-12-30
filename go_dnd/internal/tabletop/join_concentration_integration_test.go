//go:build integration

package tabletop

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/httpx"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

// A player puts the DM's cleric's Bless on their own characters, up to what Bless affects; they can't start the
// cleric on another spell. A DM past the count is warned.
func TestJoiningConcentration(t *testing.T) {
	pool := soloDatabase(t)
	ctx := context.Background()
	aria, player, bless, guidance := soloCharacter(t, pool)
	dm, cleric, brin := uuid.New(), uuid.New(), uuid.New()
	campaignID, sceneID, goblin, orc := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'dm', $1, $1)`, dm)
	exec(`INSERT INTO dnd."character" (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Cleric', $2, $2), ($3, $4, 'Brin', $4, $4)`,
		cleric, dm, brin, player)
	exec(`INSERT INTO dnd.campaign (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Blessings', $2, $2)`, campaignID, dm)
	exec(`INSERT INTO dnd.campaign_member (campaign_id, user_id, created_by, updated_by) VALUES ($1, $2, $3, $3)`,
		campaignID, player, dm)
	exec(`INSERT INTO dnd.campaign_character (campaign_id, character_id, created_by, updated_by)
		VALUES ($1, $2, $5, $5), ($1, $3, $5, $5), ($1, $4, $5, $5)`, campaignID, aria, brin, cleric, dm)
	exec(`INSERT INTO dnd_vtt.campaign_state (campaign_id, created_by, updated_by) VALUES ($1, $2, $2)`, campaignID, dm)
	exec(`INSERT INTO dnd_vtt.scene (id, campaign_id, name, width_cells, height_cells, cell_px, created_by, updated_by)
		VALUES ($1, $2, 'Hall', 10, 10, 50, $3, $3)`, sceneID, campaignID, dm)
	exec(`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, name, x, y, created_by, updated_by)
		VALUES ($1, $3, $4, 'marker', 'Goblin', 2, 2, $5, $5), ($2, $3, $4, 'marker', 'Orc', 3, 3, $5, $5)`,
		goblin, orc, campaignID, sceneID, dm)
	exec(`INSERT INTO dnd_vtt.scene_token (campaign_id, scene_id, kind, character_id, x, y, created_by, updated_by)
		VALUES ($1, $2, 'character', $3, 4, 4, $5, $5), ($1, $2, 'character', $4, 5, 5, $5, $5)`,
		campaignID, sceneID, aria, brin, dm)
	// two at 1st level, so the test reaches the count quickly
	exec(`UPDATE dnd.spell SET vtt = $2 WHERE id = $1`, bless,
		`{"modes": [{"targeting": {"options": [{"id": "targets", "count": {"kind": "up_to", "value": 2}}]}}]}`)

	stats := func(context.Context, uuid.UUID) (CharacterStats, error) { return CharacterStats{MaxHP: 20}, nil }
	run := func(user uuid.UUID, body map[string]any) ([]string, error) {
		t.Helper()
		var warnings []string
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			q := db.New(&logTx{Tx: tx})
			who, err := require(ctx, q, campaignID, user, access.ViewTable)
			if err != nil {
				return err
			}
			st, err := lock(ctx, q, campaignID, user)
			if err != nil {
				return err
			}
			scene, err := q.Scene(ctx, sceneID)
			if err != nil {
				return err
			}
			c, err := newCommand(ctx, q, who, st, scene, user, nil, fieldsOf(t, body), stats)
			if err != nil {
				return err
			}
			if _, several := body["targets"]; several {
				_, err = c.addEffects()
			} else {
				_, err = c.addEffect()
			}
			warnings = c.warnings
			return err
		})
		return warnings, err
	}
	spell := func(on map[string]any, spellID uuid.UUID, name string) map[string]any {
		body := map[string]any{"effect_kind": EffectSpell, "name": name, "spell_id": spellID, "concentration": true,
			"source_character_id": cleric}
		for k, v := range on {
			body[k] = v
		}
		return body
	}
	refused := func(err error, status int) bool {
		var problem *httpx.Error
		return errors.As(err, &problem) && problem.Status == status
	}

	if _, err := run(dm, spell(map[string]any{"token_id": goblin}, bless, "Bless")); err != nil {
		t.Fatalf("the DM casts Bless on the goblin: %v", err)
	}
	if _, err := run(player, spell(map[string]any{"character_id": aria}, guidance, "Guidance")); !refused(err, 403) {
		t.Errorf("a player starting the cleric on Guidance: %v, want 403", err)
	}
	// both of theirs is one past the count: neither gets it
	both := spell(map[string]any{"targets": []map[string]any{{"character_id": aria}, {"character_id": brin}}}, bless, "Bless")
	if _, err := run(player, both); !refused(err, 409) || err.Error() !=
		"Bless affects 2 at most and is on 1 already, and 2 were picked, so none of them got it" {
		t.Errorf("two on a Bless with room for one: %v, want 409 saying so", err)
	}
	if state, err := loadPlayState(ctx, db.New(pool), aria); err != nil || len(state.Effects) != 0 {
		t.Errorf("the first of the two kept it: %+v (%v)", state.Effects, err)
	}
	// by name, as players see it on the cleric's token
	byName := spell(map[string]any{"character_id": aria}, bless, "bless")
	delete(byName, "spell_id")
	if _, err := run(player, byName); err != nil {
		t.Fatalf("a player joins the cleric's Bless: %v", err)
	}
	state, err := loadPlayState(ctx, db.New(pool), aria)
	if err != nil || len(state.Effects) != 1 || state.Effects[0].SpellID == nil || *state.Effects[0].SpellID != bless ||
		state.Effects[0].ActiveSpellID == nil {
		t.Errorf("joined: the cleric's catalog spell and active spell, %+v (%v)", state.Effects, err)
	}
	if _, err := run(player, spell(map[string]any{"character_id": brin}, bless, "Bless")); !refused(err, 409) {
		t.Errorf("a third on a Bless for two, from a player: %v, want 409", err)
	}
	var warnings []string
	warnings, err = run(dm, spell(map[string]any{"token_id": orc}, bless, "Bless"))
	if err != nil || len(warnings) != 1 {
		t.Errorf("a third from the DM: %v, warnings %v, want it added with one warning", err, warnings)
	}
}
