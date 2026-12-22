package geom

import (
	"fmt"
	"math"
)

// MinkowskiSum returns the Minkowski sum of a and b, {p + q : p in a,
// q in b}, as a valid MultiPolygon: the area a covers when its origin
// moves over every point of b. a and b may have holes and need not be
// valid; each is first cleaned as [Clean](MultiPolygon{p}.RingSet())
// does. A polygon with no area gives an empty result.
//
// MinkowskiSum(a, b.Transform(Scale(-1, -1))) gives {p − q}, what
// Clipper2 calls the Minkowski difference. It grows a; it is not an
// erosion. The erosion of a by b, {p : p + q in a for every q in b},
// is the box of a eroded by b's box, minus the sum of −b with the parts
// of a's box outside a; the example shows how. This needs a tool with
// area: the sum with a tool of no area is empty, so the cut would be
// empty too.
//
// The sum is the union of a parallelogram for every pair of edges of a
// and b, with a translated to one vertex of each ring of b and b to one
// vertex of each ring of a. It needs 4·n·m raw vertices for inputs of n
// and m vertices; above MaxVertices it fails with [ErrTooLarge]. Two
// convex polygons without holes take a faster path: their edges merged
// by angle, n + m vertices.
//
// opt.Grid is the snap step as for [Boolean]. Zero means the smallest
// power of two with 2·(max|a| + max|b|)/Grid ≤ 2^50, where max|a| is
// a's largest |coordinate|. Both inputs are cleaned on the grid before
// the sums are formed, so every sum is exact. Parts of an input thinner
// than about Grid may vanish in that cleaning, as in [Clean]; apart from
// that, the result is within 4·Grid of the exact sum. A part that
// vanishes takes its whole sum with the other input along, which can be
// as large as the other input: with a tool b of about Grid in size the
// result may even be empty. Choose a Grid well below the thinnest part
// of both inputs, or leave it zero.
//
// Errors: [ErrNonFinite] (an [InputError] with Input 0 for a, 1 for b)
// for a NaN or infinite coordinate; [ErrTooLarge] for too many vertices
// or too much work; [ErrRange] when the coordinates do not fit the grid,
// or 2·(max|a| + max|b|) is above 2^1023.
//
// Experimental: new in 0.3.
func MinkowskiSum(a, b Polygon, opt *BoolOptions) (MultiPolygon, error) {
	const name = "MinkowskiSum"
	lim := opt.limits()
	total := 0
	ma, err := scanRings(name, 0, MultiPolygon{a}.Rings(), lim, &total)
	if err != nil {
		return nil, err
	}
	mb, err := scanRings(name, 1, MultiPolygon{b}.Rings(), lim, &total)
	if err != nil {
		return nil, err
	}
	g, err := chooseGrid(name, 2*(ma+mb), opt.grid())
	if err != nil {
		return nil, err
	}
	bo := &BoolOptions{Limits: lim, Grid: g}
	ca, err := boolean(name, OpUnion, MultiPolygon{a}.RingSet(), RingSet{}, bo)
	if err != nil {
		return nil, err
	}
	cb, err := boolean(name, OpUnion, RingSet{}, MultiPolygon{b}.RingSet(), bo)
	if err != nil || len(ca) == 0 || len(cb) == 0 {
		return nil, err
	}
	ra, rb := gridRings(ca.Rings(), g), gridRings(cb.Rings(), g)
	if len(ca) == 1 && len(cb) == 1 && len(ca[0].Holes) == 0 && len(cb[0].Holes) == 0 &&
		convexG(ra[0]) && convexG(rb[0]) {
		sum := fromGridRing(convexSumG(ra[0], rb[0]), g)
		return boolean(name, OpUnion, RingSet{Rings: []Ring{sum}, Rule: Positive}, RingSet{}, bo)
	}
	na, nb := countPoints(ra), countPoints(rb)
	if err := checkRaw(name, lim, 4*int64(na)*int64(nb)+int64(len(rb))*int64(na)+int64(len(ra))*int64(nb)); err != nil {
		return nil, err
	}
	return boolean(name, OpUnion, RingSet{Rings: fromGridRings(sumPieces(ra, rb), g), Rule: Positive}, RingSet{}, bo)
}

// sumPieces returns the pieces whose union is the Minkowski sum of the
// valid grid polygons with rings ra and rb, each turned
// counter-clockwise or, for the translated holes, clockwise inside its
// translated outer ring: every point has winding at least 0, and more
// than 0 exactly inside the sum.
func sumPieces(ra, rb []Ring) []Ring {
	pieces := parallelograms(nil, ra, rb, true)
	for _, r := range rb {
		pieces = translates(pieces, ra, r[0])
	}
	for _, r := range ra {
		pieces = translates(pieces, rb, r[0])
	}
	return pieces
}

// MinkowskiSweep returns the area shape covers as its origin moves
// along path, from the first point to the last (a tool swept along a
// tool path), as a valid MultiPolygon. shape may have holes and need
// not be valid; it is first cleaned as [MinkowskiSum] does. A path of
// one point gives shape moved to it; an empty path or a shape with no
// area gives an empty result.
//
// For a path whose ends are further apart than shape is wide, the
// result is Clipper2's MinkowskiSum(pattern, path, isClosed=false).
// Clipper2 sweeps only the boundary of the pattern, so near the ends of
// a shorter path it may leave holes that this function fills.
//
// The method, the grid and the error bound (with its warning about a
// coarse Grid) are those of [MinkowskiSum],
// with the path as the second input: the union of a parallelogram for
// every edge of shape and segment of path, with shape moved to the
// first point of path. It needs 4·n·(m−1) raw vertices for a shape of
// n vertices and a path of m.
//
// Errors: as for [MinkowskiSum], with Input 1 and Ring 0 naming the
// path.
//
// Experimental: new in 0.3.
func MinkowskiSweep(shape Polygon, path Polyline, opt *BoolOptions) (MultiPolygon, error) {
	const name = "MinkowskiSweep"
	lim := opt.limits()
	total := 0
	ms, err := scanRings(name, 0, MultiPolygon{shape}.Rings(), lim, &total)
	if err != nil {
		return nil, err
	}
	mp, err := scanRings(name, 1, []Ring{Ring(path)}, lim, &total)
	if err != nil || len(path) == 0 {
		return nil, err
	}
	g, err := chooseGrid(name, 2*(ms+mp), opt.grid())
	if err != nil {
		return nil, err
	}
	bo := &BoolOptions{Limits: lim, Grid: g}
	cs, err := boolean(name, OpUnion, MultiPolygon{shape}.RingSet(), RingSet{}, bo)
	if err != nil || len(cs) == 0 {
		return nil, err
	}
	rs := gridRings(cs.Rings(), g)
	pg := dedupeOpen(gridRings([]Ring{Ring(path)}, g)[0], false)
	ns := countPoints(rs)
	if err := checkRaw(name, lim, 4*int64(ns)*int64(len(pg)-1)+int64(ns)); err != nil {
		return nil, err
	}
	pieces := parallelograms(nil, rs, []Ring{pg}, false)
	pieces = translates(pieces, rs, pg[0])
	return boolean(name, OpUnion, RingSet{Rings: fromGridRings(pieces, g), Rule: Positive}, RingSet{}, bo)
}

// scanRings checks that the rings of input k are finite and, with the
// running total, within MaxVertices. It returns the largest
// |coordinate|.
func scanRings(name string, k int, rings []Ring, lim Limits, total *int) (float64, error) {
	m := 0.0
	for i, r := range rings {
		*total += len(r)
		if *total > lim.maxVertices() {
			return 0, fmt.Errorf("geom: %s: more than %d vertices: %w", name, lim.maxVertices(), ErrTooLarge)
		}
		for j, p := range r {
			if !p.IsFinite() {
				return 0, &InputError{Op: name, Input: k, Ring: i, Vertex: j, Err: ErrNonFinite}
			}
			m = max(m, math.Abs(p.X), math.Abs(p.Y))
		}
	}
	return m, nil
}

// checkRaw fails with ErrTooLarge when n raw vertices are over the
// limit.
func checkRaw(name string, lim Limits, n int64) error {
	if n > int64(lim.maxVertices()) {
		return fmt.Errorf("geom: %s: needs %d raw vertices, more than %d: %w", name, n, lim.maxVertices(), ErrTooLarge)
	}
	return nil
}

func countPoints(rs []Ring) int {
	n := 0
	for _, r := range rs {
		n += len(r)
	}
	return n
}

// gridRings returns rs in grid units of g. The points are already on
// the grid, so this is exact.
func gridRings(rs []Ring, g float64) []Ring {
	out := make([]Ring, len(rs))
	for i, r := range rs {
		out[i] = make(Ring, len(r))
		for j, p := range r {
			out[i][j] = toGrid(p, g)
		}
	}
	return out
}

func fromGridRing(r Ring, g float64) Ring {
	for i, p := range r {
		r[i] = fromGrid(p, g)
	}
	return r
}

func fromGridRings(rs []Ring, g float64) []Ring {
	for _, r := range rs {
		fromGridRing(r, g)
	}
	return rs
}

// crossSignG returns the sign of the cross product u×v of two grid
// vectors.
func crossSignG(u, v Point) int {
	return mulCmp(int64(u.X), int64(v.Y), int64(u.Y), int64(v.X))
}

// parallelograms appends, for each edge of the rings in as and each
// edge of the rings in bs (each segment of the one open line in bs when
// closed is false), the parallelogram they sweep, turned
// counter-clockwise. Parallel pairs have no area and are skipped. All
// points are grid points, so the sums are exact.
func parallelograms(out []Ring, as, bs []Ring, closed bool) []Ring {
	edges := func(r Ring, closed bool) int {
		if closed {
			return len(r)
		}
		return len(r) - 1
	}
	n := 0
	for _, a := range as {
		for _, b := range bs {
			n += len(a) * max(edges(b, closed), 0)
		}
	}
	buf := make([]Point, 0, 4*n)
	for _, a := range as {
		for i := range a {
			a0, a1 := a[i], a[(i+1)%len(a)]
			ea := a1.Sub(a0)
			for _, b := range bs {
				for j := range edges(b, closed) {
					b0, b1 := b[j], b[(j+1)%len(b)]
					s := crossSignG(ea, b1.Sub(b0))
					if s == 0 {
						continue
					}
					k := len(buf)
					if s > 0 {
						buf = append(buf, a0.Add(b0), a1.Add(b0), a1.Add(b1), a0.Add(b1))
					} else {
						buf = append(buf, a0.Add(b0), a0.Add(b1), a1.Add(b1), a1.Add(b0))
					}
					out = append(out, Ring(buf[k:len(buf):len(buf)]))
				}
			}
		}
	}
	return out
}

// translates appends the rings rs moved by the grid vector v.
func translates(out []Ring, rs []Ring, v Point) []Ring {
	for _, r := range rs {
		t := make(Ring, len(r))
		for i, p := range r {
			t[i] = p.Add(v)
		}
		out = append(out, t)
	}
	return out
}

// convexG reports whether the grid ring r turns left at every vertex:
// a strictly convex counter-clockwise ring.
func convexG(r Ring) bool {
	n := len(r)
	if n < 3 {
		return false
	}
	for i := range r {
		if orientG(r[(i+n-1)%n], r[i], r[(i+1)%n]) != CounterClockwise {
			return false
		}
	}
	return true
}

// convexSumG returns the Minkowski sum of two strictly convex
// counter-clockwise grid rings: start both at their lowest (then
// leftmost) vertex and merge the edges by angle. Both current edges
// always lie within half a turn of the last edge taken, so the sign of
// their cross product orders them.
func convexSumG(a, b Ring) Ring {
	low := func(r Ring) Ring {
		k := 0
		for i, p := range r {
			if p.Y < r[k].Y || p.Y == r[k].Y && p.X < r[k].X {
				k = i
			}
		}
		return append(append(Ring{}, r[k:]...), r[:k]...)
	}
	a, b = low(a), low(b)
	n, m := len(a), len(b)
	out := make(Ring, 0, n+m)
	i, j := 0, 0
	for i < n || j < m {
		out = append(out, a[i%n].Add(b[j%m]))
		var c int
		switch {
		case i == n:
			c = -1
		case j == m:
			c = 1
		default:
			c = crossSignG(a[(i+1)%n].Sub(a[i]), b[(j+1)%m].Sub(b[j]))
		}
		if c >= 0 {
			i++
		}
		if c <= 0 {
			j++
		}
	}
	return out
}
