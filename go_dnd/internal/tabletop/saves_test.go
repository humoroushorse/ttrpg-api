package tabletop

import (
	"testing"

	"github.com/humoroushorse/go_dnd/internal/dice"
)

func dying() PlayState {
	zero := int32(0)
	max := int32(20)
	return PlayState{Current: &zero, Max: &max, Effects: []Effect{}}
}

func TestAfterDeathSave(t *testing.T) {
	for _, c := range []struct {
		name               string
		start              PlayState
		rolled             saveRolled
		result             string
		successes, failure int16
		stable, up         bool
	}{
		{"a success", dying(), saveRolled{passed: true}, "Success", 1, 0, false, false},
		{"a failure", dying(), saveRolled{}, "Failure", 0, 1, false, false},
		{"a natural 1", dying(), saveRolled{natural: 1}, "Two failures", 0, 2, false, false},
		{"a natural 20", dying(), saveRolled{passed: true, natural: 20}, "Back up with 1 HP", 0, 0, false, true},
		{"the third success", withSaves(dying(), 2, 1), saveRolled{passed: true}, "Stable", 0, 0, true, false},
		{"the third failure", withSaves(dying(), 0, 2), saveRolled{}, "Dead", 0, 3, false, false},
		{"a natural 1 past three", withSaves(dying(), 0, 2), saveRolled{natural: 1}, "Dead", 0, 3, false, false},
	} {
		after, result := c.start.afterDeathSave(c.rolled, 20)
		up := after.hp() != nil && *after.hp() > 0
		if result != c.result || after.DeathSuccesses != c.successes || after.DeathFailures != c.failure ||
			after.Stable != c.stable || up != c.up {
			t.Errorf("%s: %q, %d successes, %d failures, stable %v, up %v", c.name, result, after.DeathSuccesses,
				after.DeathFailures, after.Stable, up)
		}
	}
}

func withSaves(p PlayState, successes, failures int16) PlayState {
	p.DeathSuccesses, p.DeathFailures = successes, failures
	return p
}

func TestCheckSave(t *testing.T) {
	if err := checkSave(dying(), SaveDeath); err != nil {
		t.Errorf("dying: %v", err)
	}
	stable := dying()
	stable.Stable = true
	if checkSave(stable, SaveDeath) == nil || checkSave(withSaves(dying(), 0, 3), SaveDeath) == nil ||
		checkSave(emptyPlay(), SaveDeath) == nil {
		t.Error("a death save for the stable, the dead or the standing: want a refusal")
	}
	bless, dc := "Bless", int16(12)
	concentrating := emptyPlay()
	concentrating.ConcentratingOn = &bless
	if checkSave(concentrating, SaveConcentration) == nil {
		t.Error("no save waiting: want a refusal")
	}
	concentrating.ConcentrationSaveDC = &dc
	if err := checkSave(concentrating, SaveConcentration); err != nil {
		t.Errorf("a save waiting: %v", err)
	}
}

func TestNaturalOf(t *testing.T) {
	one := 1
	for _, c := range []struct {
		terms dice.Expression
		want  int
	}{
		{dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{20}}}, 20},
		{dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{1}}}, 1},
		{dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{20, 1}, Kept: &one}}, 1},
		{dice.Expression{{Sign: 1, Count: 1, Sides: 20, Rolls: []int{12}}}, 0},
	} {
		if got := naturalOf(c.terms); got != c.want {
			t.Errorf("%+v: %d, want %d", c.terms, got, c.want)
		}
	}
}

func TestLifeNote(t *testing.T) {
	dead := withSaves(dying(), 0, 3)
	stable := dying()
	stable.Stable = true
	for _, c := range []struct {
		before, after PlayState
		want          string
	}{
		{dying(), dead, "died"},
		{dead, dead.revived(20), "revived"},
		{dying(), stable, "stable"},
		{dying(), withSaves(dying(), 1, 0), ""},
	} {
		if _, got := lifeNote(c.before, c.after); got != c.want {
			t.Errorf("%+v to %+v: %q, want %q", c.before, c.after, got, c.want)
		}
	}
}
