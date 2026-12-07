package tabletop

import "testing"

func TestMonsterSize(t *testing.T) {
	for _, c := range []struct {
		sizes []string
		want  float64
	}{
		{[]string{"Tiny"}, 0.5},
		{[]string{"Small", "Medium"}, 1},
		{[]string{"Large"}, 2},
		{[]string{"Gargantuan"}, 4},
		{nil, 1},
		{[]string{"Colossal"}, 1},
	} {
		if got := monsterSize(c.sizes); got != c.want {
			t.Errorf("monsterSize(%v) = %g, want %g", c.sizes, got, c.want)
		}
	}
}

func TestRollHitPoints(t *testing.T) {
	was := rollDie
	t.Cleanup(func() { rollDie = was })
	rollDie = func(sides int) int { return sides }
	for _, c := range []struct {
		dice string
		want int32
	}{
		{"18d10 + 36", 216},
		{"2d6", 12},
		{"1d4 - 9", 1},
		{" 3d8+1 ", 25},
	} {
		if !hitDicePattern.MatchString(c.dice) {
			t.Fatalf("%q should match the hit dice pattern", c.dice)
		}
		if got := rollHitPoints(c.dice); got != c.want {
			t.Errorf("rollHitPoints(%q) with every die at its highest = %d, want %d", c.dice, got, c.want)
		}
	}
	for _, bad := range []string{"", "135", "d8", "2d6 * 2"} {
		if hitDicePattern.MatchString(bad) {
			t.Errorf("%q isn't hit dice", bad)
		}
	}
}

func TestNearest(t *testing.T) {
	o := newOccupancy(6, 6)
	o.add(2, 2, 2) // a Large monster where the DM dropped it
	// the next Large one goes beside it, the first of the spots nearest its middle (3, 3)
	if x, y, ok := o.nearest(3, 3, 2); !ok || x != 2 || y != 0 {
		t.Errorf("got (%d, %d), want (2, 0)", x, y)
	}
	full := newOccupancy(2, 2)
	full.add(0, 0, 2)
	if _, _, ok := full.nearest(1, 1, 1); ok {
		t.Error("a full scene has no spot")
	}
}
