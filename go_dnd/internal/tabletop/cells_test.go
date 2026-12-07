package tabletop

import "testing"

func TestSpot(t *testing.T) {
	zone := &CellRect{X: 2, Y: 2, Width: 2, Height: 2}
	o := newOccupancy(10, 10)
	var placed [][2]int
	for range 4 {
		x, y, ok := o.spot(zone, 1)
		if !ok {
			t.Fatal("no room in an empty 10 × 10 scene")
		}
		placed = append(placed, [2]int{x, y})
		o.add(float64(x), float64(y), 1)
	}
	want := [][2]int{{2, 2}, {3, 2}, {2, 3}, {3, 3}}
	for i := range want {
		if placed[i] != want[i] {
			t.Fatalf("four tokens fill the 2 × 2 zone first, top-left to bottom-right: got %v, want %v", placed, want)
		}
	}
	// the zone is full: the next goes just outside it (the first of the cells nearest its middle)
	if x, y, ok := o.spot(zone, 1); !ok || x != 2 || y != 1 {
		t.Errorf("a full zone sends the next token next to it, at (2, 1); got (%d, %d)", x, y)
	}

	// a Large token needs 2 × 2 free cells; a Tiny one at a fraction still takes its cell
	o = newOccupancy(4, 4)
	o.add(1.5, 1.5, 0.5)
	if !o.free(2, 2, 2) || o.free(0, 0, 2) || o.free(1, 1, 1) || !o.free(1, 0, 1) {
		t.Error("the Tiny token at (1.5, 1.5) takes cell (1, 1), and only it")
	}
	// no zone: nearest the middle
	if x, y, _ := newOccupancy(5, 5).spot(nil, 1); x != 2 || y != 2 {
		t.Errorf("without a zone, the middle of a 5 × 5 scene is (2, 2), got (%d, %d)", x, y)
	}
	// a zone past the scene's edge is cut to it; no room at all is false
	full := newOccupancy(2, 2)
	full.add(0, 0, 2)
	if _, _, ok := full.spot(&CellRect{X: 1, Y: 1, Width: 9, Height: 9}, 1); ok {
		t.Error("a full scene has no spot")
	}
}
