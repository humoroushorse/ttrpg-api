//go:build integration

package playlog

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// A check in a character's own log keeps its unused Bardic Inspiration die; added after, the entry has it once and
// the die's effect is spent. Once the character no longer has it, it can't be added.
func TestOwnRollAddDie(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL isn't set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	userID, characterID, effectID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'inspired', $1, $1)`,
		userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO dnd."character" (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Inspired', $2, $2)`,
		characterID, userID); err != nil {
		t.Fatal(err)
	}
	bardic := sheetroll.Bonus{Key: "effect:" + effectID.String(), Label: "Bardic Inspiration", Die: "1d6",
		On: []string{"ability_check"}, Apply: sheetroll.ApplyOffered, Once: true, EffectID: &effectID}
	inspired := true
	build := func(context.Context, uuid.UUID, uuid.UUID, sheetroll.Request) (sheetroll.Built, error) {
		two := 2
		built := sheetroll.Built{Purpose: "Wisdom check", Mode: dice.Normal,
			Expression: dice.Expression{{Sign: 1, Count: 1, Sides: 20}, {Sign: 1, Value: &two, Label: "Wisdom modifier"}}}
		if inspired {
			built.Optional = []sheetroll.Bonus{bardic}
		}
		return built, nil
	}
	spender := &spentEffects{}
	h := &LogRoutes{master: pool, replica: pool, rolls: build, spender: spender}
	inTx := func(do func(tx pgx.Tx) (Entry, error)) (Entry, error) {
		var out Entry
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var err error
			out, err = do(tx)
			return err
		})
		return out, err
	}
	check, err := inTx(func(tx pgx.Tx) (Entry, error) {
		return h.rollOwn(ctx, tx, characterID, userID, sheetRollBody{Kind: sheetroll.KindCheck, Ability: "wis",
			Mode: dice.Normal}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	var before RollPayload
	if err := json.Unmarshal(check.Payload, &before); err != nil || len(before.Optional) != 1 {
		t.Fatalf("the check keeps its unused die: %+v (%v)", before.Optional, err)
	}
	add := func() (Entry, error) {
		return inTx(func(tx pgx.Tx) (Entry, error) { return h.addOwn(ctx, tx, characterID, userID, check.ID, bardic.Key) })
	}
	added, err := add()
	if err != nil {
		t.Fatal(err)
	}
	var after RollPayload
	if err := json.Unmarshal(added.Payload, &after); err != nil || len(after.Terms) != 3 || len(after.Optional) != 0 ||
		after.Total <= before.Total || len(after.Added) != 1 {
		t.Errorf("with the die: %+v (%v)", after, err)
	}
	if len(spender.ids) != 1 || spender.ids[0] != effectID {
		t.Errorf("spent %v, want the bard's die", spender.ids)
	}
	if _, err := add(); err == nil {
		t.Error("the same die added twice")
	}
	check, err = inTx(func(tx pgx.Tx) (Entry, error) {
		return h.rollOwn(ctx, tx, characterID, userID, sheetRollBody{Kind: sheetroll.KindCheck, Ability: "wis",
			Mode: dice.Normal}, nil)
	})
	if err != nil {
		t.Fatal(err)
	}
	inspired = false
	if _, err := add(); err == nil {
		t.Error("a die the character no longer has")
	}
}
