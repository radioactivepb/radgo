package outlinetext

import (
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The prefilter rejects a template for a cluster before either is
// rasterised at glyph resolution, by comparing how much of its bounding
// box each fills. A filled square fills all of its box and an "o" less
// than half, so a page of squares, dots or solid blobs tries only the
// few solid templates (period, comma, bars) instead of every glyph of
// every face. The same character in Arial-like fonts fills nearly the
// same share of its box (Liberation Sans against FreeSans, DejaVu Sans
// and Carlito: within 0.1 for the brackets and capitals checked).
// Reading text drawn in FreeSans, FreeSans Bold and DejaVu Sans gives
// the same result with the prefilter as without it for every tolerance
// from 0.25 up (TestCrossFontPrefilter); 0.15 and 0.2 lose characters.
// Without it, a row of 1,000 small squares took 9 s and read as
// "M M M ...".

// fillGrid is the raster size, along the longer side, of a fill estimate.
const fillGrid = 48

// fillTol is how far the fill of a cluster and of a template may differ.
var fillTol = 0.3

// fillOf returns the share of the box (x0, y0)-(x1, y1) that rings
// cover. Degenerate boxes count as full.
func fillOf(rings [][]drawing.Point, x0, y0, x1, y1 float64, evenOdd bool) float64 {
	w, h := x1-x0, y1-y0
	if !(w > 0 && h > 0) || math.IsInf(w, 0) || math.IsInf(h, 0) {
		return 1
	}
	px := math.Max(w, h) / fillGrid
	if !(px > 0) { // a subnormal box: px underflowed
		return 1
	}
	// Pixels are sampled at their centres, all inside the box. Each side
	// is clamped in float before the int conversion (see bitmap.col).
	side := func(v float64) int { return int(min(max(math.Round(v/px), 1), fillGrid)) }
	bw, bh := side(w), side(h)
	b := &bitmap{w: bw, h: bh, x0: x0, y0: y0, px: px, bits: make([]bool, bw*bh)}
	b.fill(rings, evenOdd)
	return float64(b.count()) / float64(len(b.bits))
}

// templateFill computes t.fill.
func templateFill(t *template) float64 {
	return fillOf(t.rings, t.minX, t.minY, t.maxX, t.maxY, false)
}

// clusterFill returns c's fill, computing it once.
func (c *framed) clusterFill() float64 {
	if !c.fillDone {
		if c.pieces() > 1 {
			c.fill = c.assembled().fill
		} else {
			c.fill = fillOf(c.rings, c.x0, c.y0, c.x1, c.y1, true)
		}
		c.fillDone = true
	}
	return c.fill
}

// mayMatch reports whether template t is worth scoring against c.
func (r *rec) mayMatch(c *framed, t *template) bool {
	shape := c.shapeChecked()
	if shape && !r.opt.NoHoleMatch && !c.holesMatch(func(n int) bool { return holesOK(n, t) }) {
		return false
	}
	if tol := r.opt.ShapeTol; shape && tol >= 0 {
		if s := c.clusterSolidity(); s < t.solLo-tol || s > t.solHi+tol {
			return false
		}
	}
	return math.Abs(c.clusterFill()-t.fill) <= fillTol
}
