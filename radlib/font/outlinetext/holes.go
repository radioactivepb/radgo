package outlinetext

import (
	"math"
	"sort"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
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
// What follows is for a cluster of one polygon; assemble.go does the same
// for a glyph in several.
//
// Holes are counted from the rings: a ring inside an odd number of others
// is a counter. A counter joined to the outline by a zero-width bridge
// (as some polygon clippers and drivers emit), or enclosed by pieces that
// share an edge, is not a ring of its own. Such input has edges that
// coincide exactly and run opposite ways (the two sides of the bridge,
// the shared edge of two pieces); seamHoles cancels those pairs, retraces
// the rings and counts again, and the larger count is used. A notch that
// rounding pinches shut, or two letters that touch, has no such pair, so
// it keeps the count from its rings. Solidity is taken from the rings as
// given.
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
func (c *framed) shapeChecked() bool { return c.pieces() > 1 || len(c.rings) <= maxShapeRings }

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

// cedilla reports whether r is a c with a cedilla.
func cedilla(r string) bool { return r == "ç" || r == "Ç" }

// holesOK reports whether a cluster with n holes may be template t. The
// ampersand has two counters in Arial and Liberation Sans but one in
// DejaVu Sans and others, so it accepts either.
func holesOK(n int, t *template) bool {
	if t.r == "&" {
		return n == 1 || n == 2
	}
	if cedilla(t.r) {
		// Its hook crosses the c in some fonts, as a second outline.
		return n <= 1
	}
	return n == t.holes
}

// minSeamHole is the smallest counter seamHoles adds, as a fraction of
// the square on the cluster's shorter side. The smallest real counter in
// eight faces at seven angles is 0.023 of it; a sliver that rounding
// leaves between coinciding edges is smaller.
const minSeamHole = 0.008

// seamCount turns seamHoles on; tests turn it off to compare with the
// count from the rings alone.
var seamCount = true

// maxSeamEdges is the most edges a cluster may have for seamHoles, about
// eight times a pair of the largest glyphs (461 points). Larger clusters,
// and clusters that retrace into more than maxShapeRings loops, keep the
// count from their rings: the inside test compares every loop with every
// other, and a ring that touches itself many times retraces into a loop
// per touch.
const maxSeamEdges = 8192

// seam is a directed edge between two vertices.
type seam struct{ a, b drawing.Point }

// seamHoles counts the counters of rings once edges that coincide exactly
// and run opposite ways have cancelled, retracing the edges left into
// rings. Counters it finds below minSeamHole are not counted. It reports
// false, and counts nothing, when no edges cancel, when the rings have
// more than maxSeamEdges edges, or when the edges left retrace into more
// than maxShapeRings loops; the caller then keeps the ring count.
func seamHoles(rings [][]drawing.Point) (int, bool) {
	n := 0
	for _, r := range rings {
		n += len(r)
	}
	if n > maxSeamEdges {
		return 0, false
	}
	count := make(map[seam]int, n)
	for _, r := range rings {
		for i := range r {
			if a, b := r[i], r[(i+1)%len(r)]; a != b {
				count[seam{a, b}]++
			}
		}
	}
	drop := map[seam]int{}
	for s, k := range count {
		if m := count[seam{s.b, s.a}]; m > 0 {
			drop[s] = min(k, m)
		}
	}
	if len(drop) == 0 {
		return 0, false
	}
	// the edges left, in ring order, by start vertex
	var edges []seam
	from := map[drawing.Point][]int{}
	for _, r := range rings {
		for i := range r {
			s := seam{r[i], r[(i+1)%len(r)]}
			if s.a == s.b {
				continue
			}
			if drop[s] > 0 {
				drop[s]--
				continue
			}
			from[s.a] = append(from[s.a], len(edges))
			edges = append(edges, s)
		}
	}
	// retrace: from each unused edge, follow at every vertex the unused
	// edge that turns furthest right, until the trace closes or stops
	used := make([]bool, len(edges))
	var loops [][]drawing.Point
	for e0 := range edges {
		if used[e0] {
			continue
		}
		var loop []drawing.Point
		for e := e0; e >= 0; {
			used[e] = true
			s := edges[e]
			loop = append(loop, s.a)
			dx, dy := s.b.X-s.a.X, s.b.Y-s.a.Y
			next, best := -1, math.Inf(1)
			for _, f := range from[s.b] {
				if used[f] {
					continue
				}
				ex, ey := edges[f].b.X-s.b.X, edges[f].b.Y-s.b.Y
				if t := math.Atan2(dx*ey-dy*ex, dx*ex+dy*ey); t < best {
					next, best = f, t
				}
			}
			e = next
		}
		loops = append(loops, loop)
		if len(loops) > maxShapeRings {
			return 0, false
		}
	}
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, r := range rings {
		for _, p := range r {
			x0, y0, x1, y1 = math.Min(x0, p.X), math.Min(y0, p.Y), math.Max(x1, p.X), math.Max(y1, p.Y)
		}
	}
	short := math.Min(x1-x0, y1-y0)
	tiny := 1e-12 * short * short
	var kept [][]drawing.Point
	var area []float64
	for _, l := range loops {
		if a := ringArea(l); math.Abs(a) > tiny {
			kept = append(kept, l)
			area = append(area, a)
		}
	}
	// a counter lies inside an odd number of loops and runs opposite to
	// the smallest one around it, as the inside of a keyhole does; pieces
	// a rounded stroke falls into touch and lie side by side
	holes := 0
	for i, l := range kept {
		if math.Abs(area[i]) < minSeamHole*short*short {
			continue
		}
		depth, around := 0, -1
		for j, q := range kept {
			if j == i {
				continue
			}
			if j != i && loopInside(l, q) {
				depth++
				if around < 0 || math.Abs(area[j]) < math.Abs(area[around]) {
					around = j
				}
			}
		}
		if depth%2 == 1 && (area[i] > 0) != (area[around] > 0) {
			holes++
		}
	}
	return holes, true
}

// loopInside reports whether loop l lies inside loop q, tested at the
// midpoint of the first edge of l that does not touch q's boundary; a
// loop whose first 16 edges all touch q is taken as not inside it.
func loopInside(l, q []drawing.Point) bool {
	for i := range l[:min(len(l), 16)] {
		a, b := l[i], l[(i+1)%len(l)]
		m := drawing.Point{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}
		if !onRing(m, q) {
			return inRing(m, q)
		}
	}
	return false
}

// onRing reports whether p lies on an edge of ring q.
func onRing(p drawing.Point, q []drawing.Point) bool {
	for i := range q {
		a, b := q[i], q[(i+1)%len(q)]
		if (p.X-a.X)*(b.Y-a.Y)-(p.Y-a.Y)*(b.X-a.X) == 0 &&
			math.Min(a.X, b.X) <= p.X && p.X <= math.Max(a.X, b.X) &&
			math.Min(a.Y, b.Y) <= p.Y && p.Y <= math.Max(a.Y, b.Y) {
			return true
		}
	}
	return false
}

// ringArea returns the signed area of ring r.
func ringArea(r []drawing.Point) float64 {
	s := 0.0
	for i := range r {
		p, q := r[i], r[(i+1)%len(r)]
		s += p.X*q.Y - q.X*p.Y
	}
	return s / 2
}

// holesMatch reports whether c's holes satisfy ok: the count from its
// rings, or else the count seamHoles finds once coinciding opposite
// edges cancel, if that is larger: a bridge or a split hides counters
// but never adds them. The seam count only adds a count that is
// accepted, never rejects one: a notch that rounding pinches shut can
// look exactly like a bridged counter, so it must not refuse what the
// rings accept.
func (c *framed) holesMatch(ok func(n int) bool) bool {
	if c.pieces() > 1 {
		return ok(c.assembled().holes)
	}
	n := c.clusterHoles()
	if ok(n) || !seamCount {
		return ok(n)
	}
	if !c.seamDone {
		c.seamHoles, c.seamed = seamHoles(c.rings)
		c.seamDone = true
	}
	return c.seamed && c.seamHoles > n && ok(c.seamHoles)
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
		if c.pieces() > 1 {
			c.sol = c.assembled().solidity
		} else {
			c.sol = solidity(c.rings)
		}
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
