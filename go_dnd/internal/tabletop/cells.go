package tabletop

import "math"

// Map-grid rules on the server. For now, where a new token goes; later distance, areas and movement
// cost, checked against the UI's geometries (shared/vtt/util) with shared fixtures.

// occupancy is which whole cells of a scene a token covers. Square and gridless scenes alike: a gridless
// token's footprint is the cells it touches, as in the UI's token index. A hex grid gets its own.
type occupancy struct {
	width, height int
	taken         []bool
}

func newOccupancy(width, height int) *occupancy {
	return &occupancy{width: width, height: height, taken: make([]bool, width*height)}
}

// add marks the cells a token at (x, y) of size cells covers; fractions count the cells they touch.
func (o *occupancy) add(x, y, size float64) {
	x0, y0 := int(math.Floor(x)), int(math.Floor(y))
	x1, y1 := int(math.Ceil(x+size)), int(math.Ceil(y+size))
	for cy := max(y0, 0); cy < min(y1, o.height); cy++ {
		for cx := max(x0, 0); cx < min(x1, o.width); cx++ {
			o.taken[cy*o.width+cx] = true
		}
	}
}

func (o *occupancy) free(x, y, size int) bool {
	if x < 0 || y < 0 || x+size > o.width || y+size > o.height {
		return false
	}
	for cy := y; cy < y+size; cy++ {
		for cx := x; cx < x+size; cx++ {
			if o.taken[cy*o.width+cx] {
				return false
			}
		}
	}
	return true
}

// spot is spotIn for a rectangular zone (nil: none).
func (o *occupancy) spot(zone *CellRect, size int) (int, int, bool) {
	var runs []CellRun
	if zone != nil {
		for y := zone.Y; y < zone.Y+zone.Height; y++ {
			runs = append(runs, CellRun{int32(y), int32(zone.X), int32(zone.X + zone.Width - 1)})
		}
	}
	return o.spotIn(runs, size)
}

// spotIn is where a new token of size whole cells goes: the free spot nearest the middle of the zone's cells on
// the scene, its whole footprint inside them, if one fits, else nearest that middle anywhere on the scene. Without
// a zone (or none of it on the scene), nearest the scene's middle. False when the scene has no room. A full scan:
// a 500 × 500 scene is 250k cells, a few milliseconds, and the usual 30 × 30 a few microseconds.
func (o *occupancy) spotIn(zone []CellRun, size int) (int, int, bool) {
	size = max(size, 1)
	in := make([]bool, o.width*o.height)
	box := CellRect{X: o.width, Y: o.height}
	right, bottom, onScene := -1, -1, false
	for _, r := range zone {
		y := int(r[0])
		if y < 0 || y >= o.height {
			continue
		}
		for x := max(int(r[1]), 0); x <= min(int(r[2]), o.width-1); x++ {
			in[y*o.width+x], onScene = true, true
			box.X, box.Y, right, bottom = min(box.X, x), min(box.Y, y), max(right, x), max(bottom, y)
		}
	}
	if !onScene {
		return o.nearest(float64(o.width)/2, float64(o.height)/2, size)
	}
	box.Width, box.Height = right-box.X+1, bottom-box.Y+1
	mx, my := float64(box.X)+float64(box.Width)/2, float64(box.Y)+float64(box.Height)/2
	inside := func(x, y int) bool {
		for cy := y; cy < y+size; cy++ {
			for cx := x; cx < x+size; cx++ {
				if !in[cy*o.width+cx] {
					return false
				}
			}
		}
		return true
	}
	if x, y, ok := o.nearestWhere(box, mx, my, size, inside); ok {
		return x, y, true
	}
	return o.nearest(mx, my, size)
}

// nearest is the free spot for size whole cells whose middle is nearest (mx, my), anywhere on the scene.
func (o *occupancy) nearest(mx, my float64, size int) (int, int, bool) {
	return o.nearestIn(CellRect{Width: o.width, Height: o.height}, mx, my, max(size, 1))
}

func (o *occupancy) nearestIn(r CellRect, mx, my float64, size int) (int, int, bool) {
	return o.nearestWhere(r, mx, my, size, nil)
}

// nearestWhere: nearestIn, among the spots ok allows (nil: all).
func (o *occupancy) nearestWhere(r CellRect, mx, my float64, size int, ok func(x, y int) bool) (int, int, bool) {
	bx, by, bd, found := 0, 0, math.Inf(1), false
	for y := r.Y; y+size <= r.Y+r.Height; y++ {
		for x := r.X; x+size <= r.X+r.Width; x++ {
			if !o.free(x, y, size) || (ok != nil && !ok(x, y)) {
				continue
			}
			// ties go to the first, top-left to bottom-right
			dx, dy := float64(x)+float64(size)/2-mx, float64(y)+float64(size)/2-my
			if d := dx*dx + dy*dy; d < bd {
				bx, by, bd, found = x, y, d, true
			}
		}
	}
	return bx, by, found
}
