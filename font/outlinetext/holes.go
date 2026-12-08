package outlinetext

import (
	"math"
	"sort"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// Junk rejection. A plotted page holds many filled shapes that are not
// text (hatch dots, arrowheads, logos, symbols). Two shape facts that do
// not depend on the font rule most of them out before scoring:
//
//   - Counters: "4", "e", "A" and "B" have one or two holes; a solid
//     blob has none. A template is tried only on a cluster with the same
//     number of holes (Options.NoHoleMatch turns this off).
//   - Solidity, the area over the area of the convex hull: a solid blob
//     is near 1, most letters 0.4 to 0.6. The same character in Liberation
//     Sans, FreeSans, DejaVu Sans (regular and bold) and Carlito differs
//     by at most 0.19 from the Liberation template of the same weight;
//     regular and bold differ by up to 0.27. A template is tried only on
//     a cluster within ShapeTol (0.2) of the range its character spans
//     over all faces and variants, since a line can be read with the
//     other weight's templates. Two touching letters always have a notch where they
//     meet (measured at most 0.71), so a cluster is read as a kerned pair
//     only below MaxPairSolidity (0.8).
//
// On random filled polygons this removes most false text; see
// junk_test.go for the numbers.
//
// Holes are counted from the rings (a ring inside an odd number of others
// is a counter) and on a raster of the shape (rasterHoles: background
// regions that do not reach the border), and the larger count is used.
// A counter joined to the outline by a zero-width bridge (as some polygon
// clippers and drivers emit), or enclosed by several touching pieces, is
// not a ring of its own, so the rings miss it; the raster does not. A
// bridge or a split can hide counters but not add them, so the larger
// count is the truer. The ring count stays because on overlapping random
// polygons the raster alone is mostly zero, which most glyphs share, and
// passes more junk. Solidity is taken from the rings as given.
//
// Counting holes and the solidity's area compare every ring with every
// other, so clusters of more than maxShapeRings rings (no glyph has more
// than a few) skip both checks; they are still scored as before. That
// keeps the work linear in the cluster's points, like the rasterising
// that follows.

// maxShapeRings is the most rings a cluster may have for the hole and
// solidity checks to apply.
const maxShapeRings = 64

// shapeChecked reports whether the hole and solidity checks apply to c.
func (c *framed) shapeChecked() bool { return len(c.rings) <= maxShapeRings }

// holeCount returns how many rings lie inside an odd number of the other
// rings: the counters of a glyph (two for "B", one for "e" or "4", none
// for "t" or a solid blob). A ring's containment is tested at its first
// vertex with the even-odd rule.
func holeCount(rings [][]drawing.Point) int {
	n := 0
	for i, rg := range rings {
		if len(rg) == 0 {
			continue
		}
		p := rg[0]
		depth := 0
		for j, q := range rings {
			if j != i && inRing(p, q) {
				depth++
			}
		}
		if depth%2 == 1 {
			n++
		}
	}
	return n
}

// inRing reports whether p is inside ring q (even-odd ray cast).
func inRing(p drawing.Point, q []drawing.Point) bool {
	in := false
	for i, j := 0, len(q)-1; i < len(q); j, i = i, i+1 {
		a, b := q[i], q[j]
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < (b.X-a.X)*(p.Y-a.Y)/(b.Y-a.Y)+a.X {
			in = !in
		}
	}
	return in
}

// holesOK reports whether a cluster with n holes may be template t. The
// ampersand has two counters in Arial and Liberation Sans but one in
// DejaVu Sans and others, so it accepts either.
func holesOK(n int, t *template) bool {
	if t.r == "&" {
		return n == 1 || n == 2
	}
	return n == t.holes
}

// holeGrid is the raster size, along the longer side, of a hole count.
const holeGrid = 96

// minHole is the smallest background region that counts as a hole, as a
// fraction of the square on the box's shorter side. The bundled glyphs'
// counters are all above 0.037 of it and the pockets a raster seals in
// sharp notches (bold N, Ω) all below 0.0004; a pair of glyphs side by
// side keeps the shorter side, so its counters stay as large.
const minHole = 0.006

// rasterHoles counts the holes of the shape the rings fill inside the
// box (x0, y0)-(x1, y1): 4-connected background regions of at least
// minHole that do not reach the border of a raster holeGrid pixels along
// the box's longer side, padded by one pixel.
// With parts nil the rings are filled together by the nonzero rule (a
// template); otherwise parts gives the number of rings of each Poly in
// turn, each filled even-odd and the fills joined, so polygons that
// overlap merge instead of leaving their overlap as a hole.
func rasterHoles(rings [][]drawing.Point, parts []int, x0, y0, x1, y1 float64) int {
	w, h := x1-x0, y1-y0
	if !(w > 0 && h > 0) || math.IsInf(w, 0) || math.IsInf(h, 0) {
		return 0
	}
	px := math.Max(w, h) / holeGrid
	bw, bh := int(math.Ceil(w/px))+3, int(math.Ceil(h/px))+3
	b := &bitmap{w: bw, h: bh, x0: x0 - px, y0: y0 - px, px: px, bits: make([]bool, bw*bh)}
	n := 0
	for _, k := range parts {
		n += k
	}
	if parts == nil {
		b.fill(rings, false)
	} else if n != len(rings) {
		b.fill(rings, true)
	} else {
		for _, k := range parts {
			b.fill(rings[:k], true)
			rings = rings[k:]
		}
	}
	// label the background row by row: each run of background pixels
	// joins the runs above it that it overlaps (4-connectivity)
	type run struct {
		a, b   int // columns [a, b)
		parent int32
		area   int
		edge   bool // reaches the border
	}
	runs := make([]run, 0, 2*bh)
	find := func(k int32) int32 {
		for runs[k].parent != k {
			runs[k].parent = runs[runs[k].parent].parent
			k = runs[k].parent
		}
		return k
	}
	prev0, prev1 := 0, 0 // runs of the row above
	for j := 0; j < bh; j++ {
		row := b.bits[j*bw : (j+1)*bw]
		cur0 := len(runs)
		p := prev0
		for i := 0; i < bw; {
			if row[i] {
				i++
				continue
			}
			a := i
			for i < bw && !row[i] {
				i++
			}
			k := int32(len(runs))
			runs = append(runs, run{a: a, b: i, parent: k, area: i - a, edge: j == 0 || j == bh-1 || a == 0 || i == bw})
			for p < prev1 && runs[p].b <= a {
				p++
			}
			for q := p; q < prev1 && runs[q].a < i; q++ {
				ra, rb := find(int32(q)), find(k)
				if ra != rb {
					runs[rb].parent = ra
					runs[ra].area += runs[rb].area
					runs[ra].edge = runs[ra].edge || runs[rb].edge
				}
			}
		}
		prev0, prev1 = cur0, len(runs)
	}
	short := float64(min(bw, bh) - 3)
	minPx := int(math.Ceil(minHole * short * short))
	holes := 0
	for k := range runs {
		if runs[k].parent == int32(k) && !runs[k].edge && runs[k].area >= minPx {
			holes++
		}
	}
	return holes
}

// holesMatch reports whether c's holes satisfy ok: the larger of the
// counts from its rings and from its raster.
func (c *framed) holesMatch(ok func(n int) bool) bool {
	n := c.clusterHoles()
	if !c.rholesDone {
		c.rholes = rasterHoles(c.rings, c.parts, c.x0, c.y0, c.x1, c.y1)
		c.rholesDone = true
	}
	return ok(max(n, c.rholes))
}

// clusterHoles returns c's hole count from its rings, computing it once.
func (c *framed) clusterHoles() int {
	if !c.holesDone {
		c.holes = holeCount(c.rings)
		c.holesDone = true
	}
	return c.holes
}

// clusterSolidity returns c's solidity, computing it once.
func (c *framed) clusterSolidity() float64 {
	if !c.solDone {
		c.sol = solidity(c.rings)
		c.solDone = true
	}
	return c.sol
}

// solidity returns the rings' area (counters subtracted) over the area of
// their convex hull: near 1 for a convex blob, lower for a shape with
// notches, such as two letters that touch.
func solidity(rings [][]drawing.Point) float64 {
	area := 0.0
	var pts []drawing.Point
	for i, rg := range rings {
		a := 0.0
		for k := range rg {
			p, q := rg[k], rg[(k+1)%len(rg)]
			a += p.X*q.Y - q.X*p.Y
		}
		a = abs(a) / 2
		depth := 0
		if len(rg) > 0 {
			for j, q := range rings {
				if j != i && inRing(rg[0], q) {
					depth++
				}
			}
		}
		if depth%2 == 1 {
			area -= a
		} else {
			area += a
		}
		pts = append(pts, rg...)
	}
	h := hullArea(pts)
	if h <= 0 {
		return 1
	}
	return area / h
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// hullArea returns the area of the convex hull of pts (monotone chain).
func hullArea(pts []drawing.Point) float64 {
	if len(pts) < 3 {
		return 0
	}
	p := append([]drawing.Point(nil), pts...)
	sortPoints(p)
	cross := func(o, a, b drawing.Point) float64 { return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X) }
	var h []drawing.Point
	for _, q := range p {
		for len(h) >= 2 && cross(h[len(h)-2], h[len(h)-1], q) <= 0 {
			h = h[:len(h)-1]
		}
		h = append(h, q)
	}
	lo := len(h) + 1
	for i := len(p) - 2; i >= 0; i-- {
		q := p[i]
		for len(h) >= lo && cross(h[len(h)-2], h[len(h)-1], q) <= 0 {
			h = h[:len(h)-1]
		}
		h = append(h, q)
	}
	a := 0.0
	for k := 0; k < len(h)-1; k++ {
		a += h[k].X*h[k+1].Y - h[k+1].X*h[k].Y
	}
	return abs(a) / 2
}

func sortPoints(p []drawing.Point) {
	sort.Slice(p, func(i, j int) bool { return p[i].X < p[j].X || (p[i].X == p[j].X && p[i].Y < p[j].Y) })
}
