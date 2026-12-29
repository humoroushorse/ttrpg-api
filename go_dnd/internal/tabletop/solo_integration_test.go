//go:build integration

// A character with no campaign's own commands, against a real database: go test -tags integration with
// TEST_DATABASE_URL a scratch database built by ../../migrations and ../../migrations_vtt (it writes rows there).
package tabletop

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/playlog"
	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

func soloDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL isn't set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// soloCharacter makes a user and a character with no campaign, and a spell to cast.
func soloCharacter(t *testing.T, pool *pgxpool.Pool) (characterID, userID, blessID, guidanceID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	userID, characterID, blessID, guidanceID = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'solo', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{userID}},
		{`INSERT INTO dnd."character" (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Solo', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{characterID, userID}},
	} {
		if _, err := pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	sourceID := uuid.New()
	// names of its own, so each test that calls this gets its own source
	if _, err := pool.Exec(ctx, `INSERT INTO dnd.source (id, slug, name, name_short, dnd_version, dnd_version_year, created_by, updated_by)
		VALUES ($1, $2, $3, $4, '5.5e', 2024, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, sourceID, "source:"+sourceID.String(),
		"Test "+sourceID.String()[:8], "T"+sourceID.String()[:6]); err != nil {
		t.Fatal(err)
	}
	for _, spell := range []struct {
		id    uuid.UUID
		name  string
		level int
	}{{blessID, "Bless " + blessID.String()[:8], 1}, {guidanceID, "Guidance " + guidanceID.String()[:8], 0}} {
		if _, err := pool.Exec(ctx, `INSERT INTO dnd.spell (id, source_id, slug, name, dnd_version, dnd_version_year,
			level, school, is_ritual, casting_time, range, has_verbal_component, has_somatic_component,
			has_material_component, has_spell_cost, are_materials_consumed, duration, is_concentration,
			description, has_saving_throw, vtt, version_key, created_by, updated_by)
			VALUES ($1, $2, $3, $4, '5.5e', 2024, $5, 'Enchantment', false, 'Action', '30 feet', true, true, false,
			        false, false, 'Concentration, up to 1 minute', true, '', false, '{}', $3, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
			spell.id, sourceID, "spell:"+spell.id.String(), spell.name, spell.level); err != nil {
			t.Fatal(err)
		}
	}
	return characterID, userID, blessID, guidanceID
}

func soloRun(t *testing.T, pool *pgxpool.Pool, characterID, userID uuid.UUID, body map[string]any) (PlayState,
	*playlog.Entry, error) {
	t.Helper()
	f := fieldsOf(t, body)
	stats := func(context.Context, uuid.UUID) (CharacterStats, error) {
		return CharacterStats{MaxHP: 20, ArmorClass: 15, Slots: []int{2, 1}, Modifiers: map[string]int{"dex": 2},
			ProficiencyBonus: 2}, nil
	}
	var state PlayState
	var entry *playlog.Entry
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockCharacterPlay(ctx, characterID); err != nil {
			return err
		}
		var err error
		state, entry, err = solo{ctx: ctx, q: q, characterID: characterID, userID: userID, f: f, stats: stats,
			rolls: soloSaves, dice: soloDice}.run()
		return err
	})
	return state, entry, err
}

// soloSaves builds a save as the sheet would: a d20, and +2 for a Constitution save. soloDice: who rolls.
var soloDice = access.DiceApp

func soloSaves(_ context.Context, _, _ uuid.UUID, r sheetroll.Request) (sheetroll.Built, error) {
	terms := dice.Expression{{Sign: 1, Count: 1, Sides: 20}}
	if r.Ability == "con" {
		two := 2
		terms = append(terms, dice.Term{Sign: 1, Value: &two, Label: "CON"})
	}
	return sheetroll.Built{Purpose: "a save", Mode: r.Mode, Expression: terms}, nil
}

// A dying character's death saves, its death and its revival, and a concentration save, with no campaign.
func TestSoloSaves(t *testing.T) {
	pool := soloDatabase(t)
	character, user, bless, _ := soloCharacter(t, pool)
	die := 10
	was := rollDie
	t.Cleanup(func() { rollDie, soloDice = was, access.DiceApp })
	rollDie = func(int) int { return die }
	run := func(body map[string]any) (PlayState, *playlog.Entry) {
		t.Helper()
		state, entry, err := soloRun(t, pool, character, user, body)
		if err != nil {
			t.Fatalf("%v: %v", body, err)
		}
		return state, entry
	}
	deathSave := map[string]any{"type": SaveRoll, "character_id": character, "save": SaveDeath}
	if _, _, err := soloRun(t, pool, character, user, deathSave); err == nil {
		t.Error("a death save at full hit points: want a refusal")
	}
	run(map[string]any{"type": HealthUpdate, "character_id": character, "damage": 25})
	state, entry := run(deathSave)
	if state.DeathSuccesses != 1 || entry == nil {
		t.Fatalf("a 10: a success, %+v %v", state, entry)
	}
	die = 1
	state, _ = run(deathSave)
	if state.DeathFailures != 2 {
		t.Errorf("a natural 1: two failures, %+v", state)
	}
	state, _ = run(deathSave)
	if !state.dead() {
		t.Fatalf("the third failure: dead, %+v", state)
	}
	if _, _, err := soloRun(t, pool, character, user, map[string]any{"type": HealthUpdate, "character_id": character,
		"heal": 5}); err == nil {
		t.Error("healing the dead: want a refusal")
	}
	state, _ = run(map[string]any{"type": HealthRevive, "character_id": character})
	if state.dead() || state.Current == nil || *state.Current != 1 {
		t.Errorf("revived: 1 hit point, %+v", state)
	}
	var notes int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM dnd.play_log WHERE character_id = $1
		AND kind = 'combat'`, character).Scan(&notes); err != nil || notes != 2 {
		t.Errorf("died and came back: %d notes (%v)", notes, err)
	}

	// concentrating on Bless, 30 damage calls for a DC 15 save; a 10 + 2 fails it and Bless ends
	run(map[string]any{"type": HealthUpdate, "character_id": character, "heal": 30})
	run(map[string]any{"type": SpellCast, "character_id": character, "spell_id": bless, "level": 1,
		"concentration": true, "duration_amount": 1, "duration_unit": "minutes"})
	state, _ = run(map[string]any{"type": HealthUpdate, "character_id": character, "damage": 30})
	if state.ConcentrationSaveDC == nil || *state.ConcentrationSaveDC != 15 {
		t.Fatalf("30 damage while concentrating: DC 15, %+v", state.ConcentrationSaveDC)
	}
	die = 10
	state, entry = run(map[string]any{"type": SaveRoll, "character_id": character, "save": SaveConcentration})
	if state.ConcentratingOn != nil || state.ConcentrationSaveDC != nil {
		t.Errorf("a failed concentration save ends it: %+v", state)
	}
	var payload playlog.RollPayload
	if err := json.Unmarshal(entry.Payload, &payload); err != nil || payload.DC != 15 || payload.Total != 12 ||
		!strings.HasPrefix(payload.Result, "Lost Bless") || payload.Kind != SaveConcentration {
		t.Errorf("the save's card: %+v (%v)", payload, err)
	}

	// down again from the 30: real dice only with the character's own setting
	told := map[string]any{"type": SaveRoll, "character_id": character, "save": SaveDeath,
		"entered": map[string]any{"outcome": "passed"}}
	if _, _, err := soloRun(t, pool, character, user, told); err == nil {
		t.Error("entered with the app rolling: want a refusal")
	}
	soloDice = access.DicePlayers
	if state, _ = run(told); state.DeathSuccesses != 1 {
		t.Errorf("an entered pass: a success, %+v", state)
	}
}

func TestSoloCommands(t *testing.T) {
	pool := soloDatabase(t)
	character, user, bless, guidance := soloCharacter(t, pool)
	run := func(body map[string]any) PlayState {
		t.Helper()
		state, _, err := soloRun(t, pool, character, user, body)
		if err != nil {
			t.Fatalf("%v: %v", body["type"], err)
		}
		return state
	}

	state := run(map[string]any{"type": HealthUpdate, "character_id": character, "damage": 7})
	if state.Current == nil || *state.Current != 13 || state.ArmorClass == nil || *state.ArmorClass != 15 {
		t.Errorf("after 7 damage: %+v", state)
	}

	state = run(map[string]any{"type": SpellCast, "character_id": character, "spell_id": bless, "level": 1,
		"concentration": true, "duration_amount": 1, "duration_unit": "minutes"})
	if len(state.SlotsUsed) != 1 || state.SlotsUsed[0] != 1 || state.ConcentratingOn == nil {
		t.Errorf("after casting Bless: slots %v, concentrating on %v", state.SlotsUsed, state.ConcentratingOn)
	}

	// a second concentration spell ends the first, as at the table
	run(map[string]any{"type": SpellCast, "character_id": character, "spell_id": guidance, "concentration": true,
		"duration_amount": 1, "duration_unit": "minutes"})
	spells, err := db.New(pool).SoloActiveSpells(context.Background(), character)
	if err != nil {
		t.Fatal(err)
	}
	if len(spells) != 1 || spells[0].SpellID == nil || *spells[0].SpellID != guidance {
		t.Errorf("going after a second concentration spell: %+v", spells)
	}

	state = run(map[string]any{"type": EffectAdd, "character_id": character, "effect_kind": EffectCondition,
		"condition": "poisoned"})
	if len(state.Effects) != 1 || state.Effects[0].Condition != "poisoned" {
		t.Errorf("after Poisoned: %+v", state.Effects)
	}

	state = run(map[string]any{"type": Rest, "rest": RestLong, "character_ids": []uuid.UUID{character}})
	if len(state.SlotsUsed) != 0 || state.ConcentratingOn != nil {
		t.Errorf("after a long rest: slots %v, concentrating on %v", state.SlotsUsed, state.ConcentratingOn)
	}
	if spells, _ := db.New(pool).SoloActiveSpells(context.Background(), character); len(spells) != 0 {
		t.Errorf("a one-minute spell outlasted a long rest: %+v", spells)
	}

	// concentration started by an effect has its active spell, and the effect points at it; a cast ends both
	state = run(map[string]any{"type": EffectAdd, "character_id": character, "effect_kind": EffectCustom,
		"name": "Hold Person", "concentration": true, "source_character_id": character})
	spells, err = db.New(pool).SoloActiveSpells(context.Background(), character)
	if err != nil {
		t.Fatal(err)
	}
	held := slices.IndexFunc(state.Effects, func(e Effect) bool { return e.Name == "Hold Person" })
	if len(spells) != 1 || !spells[0].Concentration || spells[0].SpellName != "Hold Person" || held < 0 ||
		state.Effects[held].ActiveSpellID == nil || *state.Effects[held].ActiveSpellID != spells[0].ID ||
		state.ConcentratingOn == nil || *state.ConcentratingOn != "Hold Person" {
		t.Errorf("Hold Person from an effect: spells %+v, effects %+v", spells, state.Effects)
	}
	state = run(map[string]any{"type": SpellCast, "character_id": character, "spell_id": bless, "level": 1,
		"duration_amount": 1, "duration_unit": "minutes"})
	spells, _ = db.New(pool).SoloActiveSpells(context.Background(), character)
	if len(spells) != 1 || spells[0].SpellID == nil || *spells[0].SpellID != bless || !spells[0].Concentration ||
		slices.ContainsFunc(state.Effects, func(e Effect) bool { return e.Name == "Hold Person" }) {
		t.Errorf("casting Bless (concentration from the catalog) ends Hold Person: spells %+v, effects %+v", spells,
			state.Effects)
	}
	reloaded, err := loadPlayState(context.Background(), db.New(pool), character)
	if err != nil || reloaded.ConcentratingOn == nil || !strings.HasPrefix(*reloaded.ConcentratingOn, "Bless") {
		t.Errorf("concentrating on, read from its active spell: %v (%v)", reloaded.ConcentratingOn, err)
	}

	// free dice: into its own log, @DEX from its sheet, nothing on it changed; its command_id again is the same roll
	commandID := uuid.New()
	_, entry, err := soloRun(t, pool, character, user, map[string]any{"type": DiceRoll, "command_id": commandID,
		"expression": "1d20 + @DEX # Stealth"})
	if err != nil {
		t.Fatal(err)
	}
	var payload playlog.RollPayload
	if entry == nil || entry.CampaignID != nil || entry.CharacterID == nil || *entry.CharacterID != character ||
		entry.Kind != playlog.KindRolls || json.Unmarshal(entry.Payload, &payload) != nil {
		t.Fatalf("dice.roll's entry: %+v", entry)
	}
	if payload.Source != playlog.RollSourceDice || payload.Purpose != "Stealth" || payload.Total < 3 ||
		payload.Total > 22 {
		t.Errorf("dice.roll's payload: %+v", payload)
	}
	if _, again, err := soloRun(t, pool, character, user, map[string]any{"type": DiceRoll, "command_id": commandID,
		"expression": "1d20 + @DEX # Stealth"}); err != nil || again == nil || again.ID != entry.ID {
		t.Errorf("the same command_id again: %v %+v, want the first entry", err, again)
	}

	for _, refused := range []map[string]any{
		{"type": DiceRoll, "expression": "1d20", "audience": ShareEveryone},
		{"type": DiceRoll, "expression": "1d20 + @FOO"},
		{"type": HealthUpdate, "character_id": uuid.New(), "damage": 1},
		{"type": HealthUpdate, "character_id": character, "hp_max": 30},
		{"type": TokenMove, "character_id": character},
		{"type": EffectAdd, "character_id": character, "name": "Bless", "source_character_id": uuid.New()},
	} {
		if _, _, err := soloRun(t, pool, character, user, refused); err == nil {
			t.Errorf("%v: no error", refused)
		}
	}
}
