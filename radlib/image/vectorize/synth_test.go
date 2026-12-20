package vectorize

import (
	"image"
	"math"
)

// Synthetic ink drawings for shape-accuracy tests: a pixel is ink when
// its centre lies inside the drawn shape, as a binary scan of a clean
// drawing would be.

// inkSeg draws a segment from a to b, w pixels wide, with butt ends.
func inkSeg(g *image.Gray, a, b Point, w float64) {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := math.Hypot(dx, dy)
	ux, uy := dx/l, dy/l
	inkWhere(g, func(p Point) bool {
		t := (p.X-a.X)*ux + (p.Y-a.Y)*uy
		n := -(p.X-a.X)*uy + (p.Y-a.Y)*ux
		return t >= 0 && t < l && math.Abs(n) < w/2
	})
}

// inkArc draws the arc of centre c and radius r from angle a0 to a1
// (radians, a0 < a1, y down), w pixels wide, with butt ends.
func inkArc(g *image.Gray, c Point, r, a0, a1, w float64) {
	inkWhere(g, func(p Point) bool {
		d := math.Hypot(p.X-c.X, p.Y-c.Y)
		if math.Abs(d-r) >= w/2 {
			return false
		}
		a := math.Atan2(p.Y-c.Y, p.X-c.X)
		for a < a0 {
			a += 2 * math.Pi
		}
		return a < a1
	})
}

// inkDisc draws a filled disc.
func inkDisc(g *image.Gray, c Point, r float64) {
	inkWhere(g, func(p Point) bool { return math.Hypot(p.X-c.X, p.Y-c.Y) <= r })
}

func inkWhere(g *image.Gray, in func(Point) bool) {
	b := g.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if in(Point{float64(x) + 0.5, float64(y) + 0.5}) {
				g.Pix[(y-b.Min.Y)*g.Stride+x-b.Min.X] = 0
			}
		}
	}
}
