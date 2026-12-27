package playlog

import (
	"strings"
	"testing"

	"github.com/humoroushorse/go_dnd/internal/access"
	"github.com/humoroushorse/go_dnd/internal/dice"
	"github.com/humoroushorse/go_dnd/internal/sheetroll"
)

func expression(t *testing.T, text string) dice.Expression {
	t.Helper()
	e, err := dice.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func total(n int) *int { return &n }

func TestEnterD20(t *testing.T) {
	attack := "1d20 + 5 + 1d4[Bless]"
	for _, c := range []struct {
		name    string
		entered Entered
		ok      bool
	}{
		{"the lowest", Entered{Total: total(7)}, true},
		{"the highest", Entered{Total: total(29)}, true},
		{"below", Entered{Total: total(6)}, false},
		{"above", Entered{Total: total(30)}, false},
		{"a natural 20 that fits", Entered{Total: total(27), Natural: 20}, true},
		{"a natural 20 too low for it", Entered{Total: total(12), Natural: 20}, false},
		{"a natural 1 that fits", Entered{Total: total(7), Natural: 1}, true},
		{"a natural 1 too high for it", Entered{Total: total(20), Natural: 1}, false},
		{"a natural 7", Entered{Total: total(14), Natural: 7}, false},
		{"no total", Entered{}, false},
		{"an outcome on an attack", Entered{Outcome: OutcomePassed}, false},
	} {
		var p RollPayload
		err := Enter(&p, sheetroll.KindAttack, expression(t, attack), dice.Advantage, false, c.entered)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v, want allowed %v", c.name, err, c.ok)
			continue
		}
		if !c.ok {
			continue
		}
		if p.Origin != OriginEntered || p.Total != *c.entered.Total || p.Natural != c.entered.Natural ||
			p.Expected == nil || p.Expected.Min != 7 || p.Expected.Max != 29 || p.ExpectedCritical != nil ||
			p.Note != "" || p.Mode != dice.Advantage {
			t.Errorf("%s: payload %+v", c.name, p)
		}
		if len(p.Terms) != 3 || len(p.Terms[0].Rolls) != 0 {
			t.Errorf("%s: terms %+v, want the expression unrolled", c.name, p.Terms)
		}
	}
}

func TestEnterRangeMessage(t *testing.T) {
	var p RollPayload
	err := Enter(&p, sheetroll.KindSkill, expression(t, "1d20 + 3"), dice.Normal, false, Entered{Total: total(30)})
	if err == nil || !strings.Contains(err.Error(), "4 to 23") {
		t.Errorf("err %v, want the range 4 to 23", err)
	}
}

func TestEnterDamage(t *testing.T) {
	sword := expression(t, "1d8 + 3")
	for _, c := range []struct {
		name     string
		total    int
		critical bool
		ok       bool
		note     bool
	}{
		{"in range", 7, false, true, false},
		{"past the most, a critical hit's", 15, false, true, true},
		{"past a critical hit's most", 20, false, false, false},
		{"below the least", 3, false, false, false},
		{"a critical hit in range", 19, true, true, false},
		{"past a critical hit's most when it was one", 20, true, false, false},
	} {
		expressionFor := sword
		if c.critical {
			expressionFor = sword.Doubled()
		}
		var p RollPayload
		err := Enter(&p, sheetroll.KindDamage, expressionFor, dice.Advantage, c.critical, Entered{Total: total(c.total)})
		if (err == nil) != c.ok {
			t.Errorf("%s: %v, want allowed %v", c.name, err, c.ok)
			continue
		}
		if !c.ok {
			continue
		}
		if (p.Note != "") != c.note || p.Mode != dice.Normal {
			t.Errorf("%s: note %q, mode %s", c.name, p.Note, p.Mode)
		}
		if !c.critical && (p.ExpectedCritical == nil || p.ExpectedCritical.Max != 19) {
			t.Errorf("%s: expected_critical %+v, want up to 19", c.name, p.ExpectedCritical)
		}
		if c.critical && p.ExpectedCritical != nil {
			t.Errorf("%s: a critical hit with expected_critical %+v", c.name, p.ExpectedCritical)
		}
	}
	var p RollPayload
	if err := Enter(&p, sheetroll.KindDamage, sword, dice.Normal, false, Entered{Total: total(7), Natural: 20}); err == nil {
		t.Error("damage with a natural 20: want a 422")
	}
	// damage is never below 0, so 0 is the least of 1d4 - 3
	if err := Enter(&p, sheetroll.KindDamage, expression(t, "1d4 - 3"), dice.Normal, false,
		Entered{Total: total(0)}); err != nil || p.Expected.Min != 0 {
		t.Errorf("0 damage from 1d4 - 3: %v, expected %+v", err, p.Expected)
	}
}

func TestEnterOutcome(t *testing.T) {
	save := expression(t, "1d20 + 2")
	var p RollPayload
	if err := Enter(&p, sheetroll.KindSave, save, dice.Normal, false, Entered{Outcome: OutcomeFailed}); err != nil {
		t.Fatal(err)
	}
	if p.Outcome != OutcomeFailed || p.Total != 0 || p.Expected == nil {
		t.Errorf("payload %+v", p)
	}
	if got := EnteredBody("Dexterity save", p); got != "Dexterity save: entered failed" {
		t.Errorf("body %q", got)
	}
	for name, entered := range map[string]Entered{
		"both":      {Outcome: OutcomePassed, Total: total(12)},
		"a natural": {Outcome: OutcomePassed, Natural: 20},
		"unknown":   {Outcome: "maybe"},
	} {
		if err := Enter(&RollPayload{}, sheetroll.KindSave, save, dice.Normal, false, entered); err == nil {
			t.Errorf("%s: want a 422", name)
		}
	}
	if err := Enter(&RollPayload{}, sheetroll.KindCheck, save, dice.Normal, false,
		Entered{Outcome: OutcomePassed}); err == nil {
		t.Error("an outcome on a check: want a 422")
	}
}

func TestEnteredBody(t *testing.T) {
	var p RollPayload
	if err := Enter(&p, sheetroll.KindAttack, expression(t, "1d20 + 5"), dice.Normal, false,
		Entered{Total: total(25), Natural: 20}); err != nil {
		t.Fatal(err)
	}
	p.Purpose = "Longsword attack"
	if got := p.Body(); got != "Longsword attack: entered 25, a natural 20 (1d20 + 5)" {
		t.Errorf("body %q", got)
	}
	if !p.natural20() {
		t.Error("an entered natural 20 isn't one for its damage")
	}
}

func TestAllowEntered(t *testing.T) {
	entered := &Entered{Total: total(10)}
	if err := AllowEntered(nil, access.DiceApp, true); err != nil {
		t.Errorf("nothing entered: %v", err)
	}
	if err := AllowEntered(entered, access.DicePlayers, true); err != nil {
		t.Errorf("players roll their own: %v", err)
	}
	if err := AllowEntered(entered, access.DiceApp, true); err == nil || !strings.Contains(err.Error(), "campaign") {
		t.Errorf("the campaign's app rolls: %v", err)
	}
	if err := AllowEntered(entered, access.DiceApp, false); err == nil || !strings.Contains(err.Error(), "character") {
		t.Errorf("the character's app rolls: %v", err)
	}
}
