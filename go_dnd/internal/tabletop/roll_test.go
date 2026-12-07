package tabletop

import (
	"testing"

	"github.com/google/uuid"

	db "github.com/humoroushorse/go_dnd/internal/repository/tabletop"
)

func TestRollModes(t *testing.T) {
	was := rollD20
	t.Cleanup(func() { rollD20 = was })
	for _, c := range []struct {
		mode string
		dice []int32
		kept int32
	}{
		{RollNormal, []int32{5}, 5},
		{RollAdvantage, []int32{5, 17}, 17},
		{RollAdvantage, []int32{17, 5}, 17},
		{RollDisadvantage, []int32{5, 17}, 5},
		{RollDisadvantage, []int32{17, 5}, 5},
	} {
		next := 0
		rollD20 = func() int32 { next++; return c.dice[next-1] }
		token := uuid.New()
		f := &fight{}
		cb := db.DndVttCombatant{TokenID: token, InitiativeBonus: 2}
		if err := (&command{}).roll(f, &cb, TokenRecord{Kind: "marker"}, c.mode); err != nil {
			t.Fatal(err)
		}
		if *cb.Roll != c.kept || *cb.Initiative != c.kept+2 {
			t.Errorf("%s with %v: kept %d (initiative %d), want %d", c.mode, c.dice, *cb.Roll, *cb.Initiative, c.kept)
		}
		dice, both := f.dice[token]
		if both != (len(c.dice) == 2) || (both && (dice[0] != c.dice[0] || dice[1] != c.dice[1])) {
			t.Errorf("%s with %v: the fight kept %v", c.mode, c.dice, dice)
		}
	}
}
