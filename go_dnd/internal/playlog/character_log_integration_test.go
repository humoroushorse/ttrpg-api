//go:build integration

// A character with no campaign's own log, against a real database: go test -tags integration with
// TEST_DATABASE_URL a scratch database built by ../../migrations (it writes rows there).
package playlog

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	db "github.com/humoroushorse/go_dnd/internal/repository/playlog"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

// spentEffects records what a roll used up.
type spentEffects struct{ ids []uuid.UUID }

func (s *spentEffects) SpendEffects(context.Context, pgx.Tx, access.Campaign, uuid.UUID, []uuid.UUID,
	uuid.UUID) (func(context.Context), error) {
	return nil, nil
}

func (s *spentEffects) SpendOwnEffects(_ context.Context, _ pgx.Tx, _ uuid.UUID, ids []uuid.UUID, _ uuid.UUID) error {
	s.ids = append(s.ids, ids...)
	return nil
}

func TestOwnLogRolls(t *testing.T) {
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
	userID, characterID, dieID := uuid.New(), uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'own', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
		userID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO dnd."character" (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Lone Hero', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
		characterID, userID); err != nil {
		t.Fatal(err)
	}
	var campaignSeen []uuid.UUID
	var damageAsked []sheetroll.Request
	clubKey, trueStrike := "item:"+uuid.NewString(), uuid.New()
	build := func(_ context.Context, campaignID, _ uuid.UUID, r sheetroll.Request) (sheetroll.Built, error) {
		campaignSeen = append(campaignSeen, campaignID)
		seven := 7
		if r.Kind == sheetroll.KindInitiative {
			return sheetroll.Built{Purpose: "Initiative", Mode: r.Mode,
				Expression: dice.Expression{{Sign: 1, Count: 1, Sides: 20}, {Sign: 1, Value: &seven, Label: "DEX"}}}, nil
		}
		if r.Kind == sheetroll.KindDamage {
			damageAsked = append(damageAsked, r)
			club := dice.Expression{{Sign: 1, Count: 1, Sides: 6}}
			if r.Critical {
				club = club.Doubled()
			}
			return sheetroll.Built{Purpose: "Club damage", Mode: dice.Normal, Expression: club}, nil
		}
		offer := &sheetroll.DamageOffer{Attack: "Club"} // a card from before attack keys
		switch r.Attack {
		case clubKey:
			offer = &sheetroll.DamageOffer{Key: clubKey, Attack: "Club"}
		case clubKey + " (True Strike)":
			offer = &sheetroll.DamageOffer{Key: clubKey, Attack: "Club (True Strike)", Variants: []uuid.UUID{trueStrike}}
		}
		return sheetroll.Built{Purpose: "Club attack", Mode: dice.Normal, Spent: []uuid.UUID{dieID},
			Damage:     offer,
			Expression: dice.Expression{{Sign: 1, Count: 1, Sides: 20}, {Sign: 1, Value: &seven, Label: "Bonus"}}}, nil
	}
	spender := &spentEffects{}
	h := &LogRoutes{master: pool, replica: pool, rolls: build, spender: spender}
	// who writes: the rate limit counts each writer's rolls
	writer := userID
	roll := func(body sheetRollBody, opID *uuid.UUID) (Entry, error) {
		var out Entry
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var err error
			out, err = h.rollOwn(ctx, tx, characterID, writer, body, opID)
			return err
		})
		return out, err
	}

	opID := uuid.New()
	attack, err := roll(sheetRollBody{Kind: sheetroll.KindAttack, Attack: "Club", Mode: dice.Normal}, &opID)
	if err != nil {
		t.Fatal(err)
	}
	if attack.CampaignID != nil || attack.CharacterID == nil || *attack.CharacterID != characterID ||
		attack.Speaker != "Lone Hero" {
		t.Errorf("the attack's entry: %+v", attack)
	}
	if len(campaignSeen) != 1 || campaignSeen[0] != uuid.Nil {
		t.Errorf("built for campaigns %v, want none", campaignSeen)
	}
	if len(spender.ids) != 1 || spender.ids[0] != dieID {
		t.Errorf("spent %v, want the die's effect", spender.ids)
	}
	if again, err := roll(sheetRollBody{Kind: sheetroll.KindAttack, Attack: "Club", Mode: dice.Normal}, &opID); err != nil ||
		again.ID != attack.ID {
		t.Errorf("the same Op-Id again: %v %+v, want the first entry", err, again)
	}

	damage, err := roll(sheetRollBody{Kind: sheetroll.KindDamage, ParentEntryID: &attack.ID, Mode: dice.Normal}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roll(sheetRollBody{Kind: sheetroll.KindDamage, ParentEntryID: &attack.ID, Mode: dice.Normal}, nil); err == nil {
		t.Error("the attack's damage rolled twice")
	}
	// initiative with no campaign is a sheet roll's card like any other
	initiative, err := roll(sheetRollBody{Kind: sheetroll.KindInitiative, Mode: dice.Advantage}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var payload RollPayload
	if err := json.Unmarshal(initiative.Payload, &payload); err != nil || payload.Kind != sheetroll.KindInitiative ||
		payload.Source != RollSourceSheet || payload.Mode != dice.Advantage || payload.Total < 8 || payload.Total > 27 {
		t.Errorf("the initiative card: %+v (%v)", payload, err)
	}
	page, err := db.New(pool).CharacterLogPage(ctx, db.CharacterLogPageParams{CharacterID: characterID, Kinds: []string{},
		PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 3 || page[0].ID != initiative.ID || page[1].ID != damage.ID || page[2].ID != attack.ID {
		t.Errorf("the log's page: %d entries", len(page))
	}
	// rolled with real dice: the total as told, its natural 20 making the damage a critical hit's
	entered, err := roll(sheetRollBody{Kind: sheetroll.KindAttack, Attack: "Club", Mode: dice.Normal,
		Entered: &Entered{Total: total(27), Natural: 20}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var told RollPayload
	if err := json.Unmarshal(entered.Payload, &told); err != nil || told.Origin != OriginEntered || told.Total != 27 ||
		told.Natural != 20 || told.Expected == nil || told.Expected.Max != 27 || len(told.Terms[0].Rolls) != 0 {
		t.Errorf("the entered attack: %+v (%v)", told, err)
	}
	if entered.Body != "Club attack: entered 27, a natural 20 (1d20 + 7)" {
		t.Errorf("the entered attack's body: %q", entered.Body)
	}
	if _, err := roll(sheetRollBody{Kind: sheetroll.KindDamage, ParentEntryID: &entered.ID,
		Entered: &Entered{Total: total(13)}}, nil); err == nil {
		t.Error("13 damage from a critical 1d6: want a 422")
	}
	critical, err := roll(sheetRollBody{Kind: sheetroll.KindDamage, ParentEntryID: &entered.ID,
		Entered: &Entered{Total: total(11)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(critical.Payload, &told); err != nil || !told.Critical || told.Total != 11 ||
		told.ExpectedCritical != nil || told.Note != "" {
		t.Errorf("the entered critical damage: %+v (%v)", told, err)
	}
	// the server's rolls say so too
	if err := json.Unmarshal(attack.Payload, &told); err != nil || told.Origin != OriginServer {
		t.Errorf("the server's attack: origin %q (%v)", told.Origin, err)
	}

	// damage names the card's attack by its key, with the spells that changed the to-hit (none is none, not what's
	// Always on now); a card from before keys by its name, with what's Always on. An editor rolls these, under
	// their own rate limit
	writer = uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'own editor', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`,
		writer); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		attack   string
		variants []uuid.UUID
	}{{clubKey + " (True Strike)", []uuid.UUID{trueStrike}}, {clubKey, []uuid.UUID{}}} {
		keyed, err := roll(sheetRollBody{Kind: sheetroll.KindAttack, Attack: c.attack, Mode: dice.Normal}, nil)
		if err != nil {
			t.Fatal(err)
		}
		damageAsked = nil
		if _, err := roll(sheetRollBody{Kind: sheetroll.KindDamage, ParentEntryID: &keyed.ID}, nil); err != nil {
			t.Fatal(err)
		}
		if len(damageAsked) != 1 || damageAsked[0].Attack != clubKey || damageAsked[0].Variants == nil ||
			len(damageAsked[0].Variants) != len(c.variants) || (len(c.variants) == 1 && damageAsked[0].Variants[0] != trueStrike) ||
			damageAsked[0].AttackName == "" {
			t.Errorf("%s: the damage asked %+v", c.attack, damageAsked)
		}
	}
	damageAsked = nil
	old, err := roll(sheetRollBody{Kind: sheetroll.KindAttack, Attack: "Club", Mode: dice.Normal}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roll(sheetRollBody{Kind: sheetroll.KindDamage, ParentEntryID: &old.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if len(damageAsked) != 1 || damageAsked[0].Attack != "Club" || damageAsked[0].Variants != nil {
		t.Errorf("a card from before keys: the damage asked %+v", damageAsked)
	}
}

// waitingFight is a fight waiting for every character's initiative.
type waitingFight struct{ rolled []uuid.UUID }

func (w *waitingFight) SheetInitiative(_ context.Context, _ pgx.Tx, _ access.Campaign, characterID, _ uuid.UUID,
	_ string, _ *Entered, _ *uuid.UUID) (*Entry, func(context.Context), error) {
	w.rolled = append(w.rolled, characterID)
	return &Entry{ID: uuid.New()}, func(context.Context) {}, nil
}

// The sheet's initiative goes to the fight only for the character's owner or the campaign's DMs.
func TestFightInitiativeRoller(t *testing.T) {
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
	dmID, playerID, otherID, characterID, campaignID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO dnd."user" (id, keycloak_id, username, created_by, updated_by) VALUES ($1, gen_random_uuid(), 'dm', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001'),
			($2, gen_random_uuid(), 'player', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001'), ($3, gen_random_uuid(), 'other', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{dmID, playerID, otherID}},
		{`INSERT INTO dnd.campaign (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Fight', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{campaignID, dmID}},
		{`INSERT INTO dnd."character" (id, owner_id, name, created_by, updated_by) VALUES ($1, $2, 'Quick', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{characterID, playerID}},
		{`INSERT INTO dnd.campaign_character (campaign_id, character_id, created_by, updated_by) VALUES ($1, $2, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000001')`, []any{campaignID, characterID}},
	} {
		if _, err := pool.Exec(ctx, statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	fight := &waitingFight{}
	h := &LogRoutes{master: pool, replica: pool, initiative: fight}
	for _, c := range []struct {
		userID uuid.UUID
		dm, ok bool
	}{{playerID, false, true}, {dmID, true, true}, {otherID, false, false}} {
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			entry, _, err := h.fightInitiative(ctx, tx, access.Campaign{ID: campaignID}, SheetRoll{CampaignID: campaignID,
				UserID: c.userID, DM: c.dm, CharacterID: &characterID, Mode: dice.Normal})
			if err == nil && entry == nil {
				t.Errorf("%v: no entry", c.userID)
			}
			return err
		})
		if (err == nil) != c.ok {
			t.Errorf("user %v (DM %v): %v, want allowed %v", c.userID, c.dm, err, c.ok)
		}
	}
	if len(fight.rolled) != 2 {
		t.Errorf("the fight rolled for %d, want the owner's and the DM's", len(fight.rolled))
	}
}
