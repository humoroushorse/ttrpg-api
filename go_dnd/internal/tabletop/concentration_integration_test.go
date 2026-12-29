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

// At a campaign's table: Bless on two tokens is one active spell, which both effects point at; a turn that ends it
// keeps it and what it held up, and turn.previous puts both back.
func TestCampaignConcentration(t *testing.T) {
	pool := soloDatabase(t)
	ctx := context.Background()
	character, user, bless, _ := soloCharacter(t, pool)
	campaignID, sceneID, goblin, orc := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO dnd.campaign (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Blessed', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{campaignID, user}},
		{`INSERT INTO dnd.campaign_character (campaign_id, character_id, created_by, updated_by) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{campaignID, character}},
		{`INSERT INTO dnd_vtt.scene (id, campaign_id, name, width_cells, height_cells, cell_px, created_by, updated_by)
			VALUES ($1, $2, 'Hall', 10, 10, 50, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{sceneID, campaignID}},
		{`INSERT INTO dnd_vtt.scene_token (id, campaign_id, scene_id, kind, name, x, y, created_by, updated_by)
			VALUES ($1, $2, $3, 'marker', 'Goblin', 2, 2, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001'), ($4, $2, $3, 'marker', 'Orc', 3, 3, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
			[]any{goblin, campaignID, sceneID, orc}},
	} {
		if _, err := pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	stats := func(context.Context, uuid.UUID) (CharacterStats, error) { return CharacterStats{MaxHP: 20}, nil }
	run := func(body map[string]any, do func(c *command) error) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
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
			return do(c)
		}); err != nil {
			t.Fatal(err)
		}
	}
	addEffect := func(c *command) error { _, err := c.addEffect(); return err }
	for _, token := range []uuid.UUID{goblin, orc} {
		run(map[string]any{"token_id": token, "effect_kind": EffectSpell, "name": "Bless", "spell_id": bless,
			"concentration": true, "source_character_id": character}, addEffect)
	}
	q := db.New(pool)
	rows, err := q.CharacterConcentrationSpells(ctx, db.CharacterConcentrationSpellsParams{CampaignID: campaignID,
		CharacterID: character})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].SpellID == nil || *rows[0].SpellID != bless {
		t.Fatalf("Bless on two tokens: one active spell, %+v", rows)
	}
	held := func(token uuid.UUID) []Effect {
		t.Helper()
		m, err := q.Token(ctx, db.TokenParams{ID: token, CampaignID: campaignID})
		if err != nil {
			t.Fatal(err)
		}
		return markerPlay(m).Effects
	}
	for _, token := range []uuid.UUID{goblin, orc} {
		if effects := held(token); len(effects) != 1 || effects[0].ActiveSpellID == nil ||
			*effects[0].ActiveSpellID != rows[0].ID {
			t.Errorf("token %s: %+v", token, effects)
		}
	}
	if state, err := loadPlayState(ctx, q, character); err != nil || state.ConcentratingOn == nil {
		t.Errorf("concentrating, read from the active spell: %+v (%v)", state.ConcentratingOn, err)
	}

	// a turn ends it (its time ran out): what it took is kept, and turn.previous puts it back
	var spells []endedSpell
	var ended []endedEffect
	run(map[string]any{}, func(c *command) error {
		c.ended, c.endedSpells = &ended, &spells
		_, err := c.endSpells(rows, EndedByTime)
		return err
	})
	if len(spells) != 1 || spells[0].ID != rows[0].ID || len(ended) != 2 || len(held(goblin)) != 0 {
		t.Fatalf("the turn's record: spells %+v, effects %+v", spells, ended)
	}
	if state, _ := loadPlayState(ctx, q, character); state.ConcentratingOn != nil {
		t.Errorf("its concentration ended with it: %v", *state.ConcentratingOn)
	}
	run(map[string]any{}, func(c *command) error {
		if _, err := c.restoreSpells(spells); err != nil {
			return err
		}
		_, err := c.restoreEffects(ended)
		return err
	})
	back, err := q.CharacterConcentrationSpells(ctx, db.CharacterConcentrationSpellsParams{CampaignID: campaignID,
		CharacterID: character})
	if err != nil || len(back) != 1 || back[0].ID != rows[0].ID || len(held(goblin)) != 1 || len(held(orc)) != 1 {
		t.Errorf("turn.previous: spells %+v, effects %+v and %+v (%v)", back, held(goblin), held(orc), err)
	}
	if state, _ := loadPlayState(ctx, q, character); state.ConcentratingOn == nil {
		t.Error("concentrating again after turn.previous")
	}
}
