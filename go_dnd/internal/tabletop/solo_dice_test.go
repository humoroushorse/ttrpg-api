package tabletop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/dice"
)

func fieldsOf(t *testing.T, body map[string]any) fields {
	t.Helper()
	f := fields{}
	for key, value := range body {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		f[key] = raw
	}
	return f
}

func TestDiceRollFields(t *testing.T) {
	asked, err := fieldsOf(t, map[string]any{"expression": "1d20 + @DEX adv # Stealth"}).diceRoll()
	if err != nil {
		t.Fatal(err)
	}
	if asked.mode != dice.Advantage || asked.purpose != "Stealth" || asked.title() != "Stealth" ||
		len(asked.expression.Refs()) != 1 {
		t.Errorf("the line's mode and purpose: %+v", asked)
	}
	asked, err = fieldsOf(t, map[string]any{"expression": "2d6", "mode": dice.Disadvantage}).diceRoll()
	if err != nil || asked.mode != dice.Disadvantage || asked.title() != manualRollTitle {
		t.Errorf("mode from the field, no purpose: %+v %v", asked, err)
	}
	for _, refused := range []map[string]any{
		{},
		{"expression": "1d20 + 2 adv", "mode": dice.Disadvantage},
		{"expression": "1d20", "purpose": strings.Repeat("x", dice.MaxPurpose+1)},
		{"expression": "1d"},
	} {
		if _, err := fieldsOf(t, refused).diceRoll(); err == nil {
			t.Errorf("%v: no error", refused)
		}
	}
}

func TestResolveRefs(t *testing.T) {
	ctx := context.Background()
	stats := func(context.Context, uuid.UUID) (CharacterStats, error) {
		return CharacterStats{Modifiers: map[string]int{"dex": 3}, ProficiencyBonus: 2}, nil
	}
	line, err := dice.ParseLine("1d20 + @DEX + @PB")
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	resolved, err := resolveRefs(ctx, stats, line.Expression, &id)
	if err != nil {
		t.Fatal(err)
	}
	_, total, err := dice.Roll(resolved, dice.Normal, func(int) int { return 10 })
	if err != nil || total != 15 {
		t.Errorf("1d20 (10) + @DEX (3) + @PB (2) = %d, %v; want 15", total, err)
	}
	if _, err := resolveRefs(ctx, nil, line.Expression, &id); err == nil {
		t.Error("@DEX with no sheet: no error")
	}
	if _, err := resolveRefs(ctx, stats, line.Expression, nil); err == nil {
		t.Error("@DEX with no character: no error")
	}
}

// solo dice.roll refuses the table's fields before it reads anything.
func TestSoloDiceRollFields(t *testing.T) {
	character := uuid.New()
	for _, refused := range []map[string]any{
		{"type": DiceRoll, "expression": "1d20", "audience": ShareDMs},
		{"type": DiceRoll, "expression": "1d20", "character_id": uuid.New()},
	} {
		s := solo{ctx: context.Background(), characterID: character, f: fieldsOf(t, refused)}
		if _, _, err := s.run(); err == nil {
			t.Errorf("%v: no error", refused)
		}
	}
}
