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

// spot is where a new token of size whole cells goes: the free spot nearest the zone's middle, inside
// the zone (cut to the scene) if one fits, else anywhere on the scene. Without a zone, nearest the
// scene's middle. False when the scene has no room. A full scan: a 500 × 500 scene is 250k cells, a few
// milliseconds, and the usual 30 × 30 a few microseconds.
func (o *occupancy) spot(zone *CellRect, size int) (int, int, bool) {
	size = max(size, 1)
	area := CellRect{Width: o.width, Height: o.height}
	if zone != nil {
		x0, y0 := max(zone.X, 0), max(zone.Y, 0)
		x1, y1 := min(zone.X+zone.Width, o.width), min(zone.Y+zone.Height, o.height)
		if x1 > x0 && y1 > y0 {
			area = CellRect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
		}
	}
	mx, my := float64(area.X)+float64(area.Width)/2, float64(area.Y)+float64(area.Height)/2
	if x, y, ok := o.nearestIn(area, mx, my, size); ok {
		return x, y, true
	}
	return o.nearest(mx, my, size)
}

// nearest is the free spot for size whole cells whose middle is nearest (mx, my), anywhere on the scene.
func (o *occupancy) nearest(mx, my float64, size int) (int, int, bool) {
	return o.nearestIn(CellRect{Width: o.width, Height: o.height}, mx, my, max(size, 1))
}

func (o *occupancy) nearestIn(r CellRect, mx, my float64, size int) (int, int, bool) {
	bx, by, bd, found := 0, 0, math.Inf(1), false
	for y := r.Y; y+size <= r.Y+r.Height; y++ {
		for x := r.X; x+size <= r.X+r.Width; x++ {
			if !o.free(x, y, size) {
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
