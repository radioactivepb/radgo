package outlinetext

import (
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
// Both facts are taken from the rings as given: a counter must be a ring
// of its own. Input that joins counters to the outline (simple polygons
// with a bridge, as some polygon clippers emit) or splits glyphs into
// pieces that only together enclose a counter needs Options.NoHoleMatch.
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

// clusterHoles returns c's hole count, computing it once.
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
