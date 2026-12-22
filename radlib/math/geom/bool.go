package geom

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
)

// BoolOp is a polygon boolean operation.
//
// Experimental: new in 0.3.
type BoolOp uint8

// Boolean operations.
//
// Experimental: new in 0.3.
const (
	OpUnion        BoolOp = iota // in the subject or the clip
	OpIntersection               // in both
	OpDifference                 // in the subject and not in the clip
	OpXor                        // in exactly one
)

// String returns "union", "intersection", "difference" or "xor", or
// "BoolOp(n)" for an unknown value.
//
// Experimental: new in 0.3.
func (o BoolOp) String() string {
	switch o {
	case OpUnion:
		return "union"
	case OpIntersection:
		return "intersection"
	case OpDifference:
		return "difference"
	case OpXor:
		return "xor"
	}
	return "BoolOp(" + strconv.Itoa(int(o)) + ")"
}

func (o BoolOp) apply(s, c bool) bool {
	switch o {
	case OpUnion:
		return s || c
	case OpIntersection:
		return s && c
	case OpDifference:
		return s && !c
	}
	return s != c
}

// RingSet is a region given as rings under a fill rule, as in SVG, PDF
// or Clipper2: the rings may turn either way, overlap and cross
// themselves, and a point is in the region when the sum of the rings'
// winding numbers around it is filled under Rule.
//
// Experimental: new in 0.3.
type RingSet struct {
	Rings []Ring
	Rule  FillRule // zero is NonZero
}

// RingSet returns mp's rings with each Outer turned counter-clockwise
// and each hole clockwise (by the exact sign of the ring's signed area,
// so that a ring that crosses itself keeps the direction of most of its
// area) under the Positive rule. When every polygon is valid by itself it
// encloses exactly the union of the polygons, whether or not they
// overlap.
//
// An invalid polygon can take area away from the others, because the
// winding numbers of all rings add up: a loop that turns against the
// rest of its ring, or a hole outside its Outer, cancels what it
// overlaps of another polygon. Clean such polygons one at a time first,
// with [Clean](MultiPolygon{p}.RingSet(), nil).
//
// Experimental: new in 0.3.
func (mp MultiPolygon) RingSet() RingSet {
	var rs RingSet
	rs.Rule = Positive
	orient := func(r Ring, want Orientation) Ring {
		if a := areaSign(r); (a > 0 && want == Clockwise) || (a < 0 && want == CounterClockwise) {
			return r.Reverse()
		}
		return r
	}
	for _, p := range mp {
		rs.Rings = append(rs.Rings, orient(p.Outer, CounterClockwise))
		for _, h := range p.Holes {
			rs.Rings = append(rs.Rings, orient(h, Clockwise))
		}
	}
	return rs
}

// areaSign returns the exact sign of r's signed area (the shoelace sum),
// or 0 for a ring with a non-finite coordinate. A float64 sum with an
// error bound decides almost always; math/big decides the rest.
func areaSign(r Ring) int {
	if len(r) < 3 {
		return 0
	}
	for _, p := range r {
		if !p.IsFinite() {
			return 0
		}
	}
	o := r[0]
	var k kahan
	sum := 0.0
	for i := 1; i+1 < len(r); i++ {
		a, b := r[i].Sub(o), r[i+1].Sub(o)
		l, m := float64(a.X*b.Y), float64(a.Y*b.X)
		k.add(l - m)
		sum += math.Abs(l) + math.Abs(m)
	}
	area := k.sum()
	if finite(area) && sum <= math.MaxFloat64 && sum > filterMin && math.Abs(area) > float64(len(r)+8)*epsilon*sum {
		if area > 0 {
			return 1
		}
		return -1
	}
	// Exact: every product of two float64 values and their sum fit in
	// this many bits.
	const prec = 2*2151 + 64
	acc := new(big.Float).SetPrec(prec)
	t := new(big.Float).SetPrec(prec)
	for i := range r {
		p, q := r[i], r[(i+1)%len(r)]
		t.SetFloat64(p.X)
		t.Mul(t, new(big.Float).SetFloat64(q.Y))
		acc.Add(acc, t)
		t.SetFloat64(p.Y)
		t.Mul(t, new(big.Float).SetFloat64(q.X))
		acc.Sub(acc, t)
	}
	return acc.Sign()
}

// BoolOptions configures the snapping engine behind [Boolean], the
// offsets and the Minkowski sums. The zero value is ready to use.
//
// Experimental: new in 0.3.
type BoolOptions struct {
	Limits

	// Grid is the snap step in coordinate units: every output vertex is
	// a multiple of it. It is rounded down to a power of two, so that
	// the multiples are exact in float64. Zero means automatic: the
	// smallest power of two with (largest |coordinate|)/Grid ≤ 2^50, which
	// keeps about 15 significant digits. A coarser grid merges vertices
	// closer than about Grid and removes slivers thinner than that.
	//
	// Input whose vertices are multiples of Grid and whose edges cross
	// only at such multiples (or not at all) is computed exactly: whole
	// numbers with a Grid of 1, for example. An edge crossing anywhere
	// else is rounded, and that can move the two edges, and others that
	// pass within a step of their vertices, by up to Grid·√2/2. With
	// features only a few steps in size that is a visible change, such as
	// a triangle of one step that vanishes; choose a finer Grid, or leave
	// it zero, when that matters.
	//
	// A Grid so small that a coordinate is more than 2^50 steps fails
	// with ErrRange, and so does any |coordinate| above 2^1023. A
	// negative Grid, or one above 2^1023, fails with ErrInvalid.
	Grid float64
}

func (o *BoolOptions) limits() Limits {
	if o == nil {
		return Limits{}
	}
	return o.Limits
}

func (o *BoolOptions) grid() float64 {
	if o == nil {
		return 0
	}
	return o.Grid
}

// Boolean returns op applied to the regions of subject and clip, as a
// valid MultiPolygon (see [Polygon.Validate]).
//
// The work is exact except for one rounding: every input vertex and
// every crossing of two edges is snapped to the grid of [BoolOptions]
// (snap rounding). A vertex moves at most Grid·√2/2 when it is rounded,
// and an edge at most that much again when it is led through the rounded
// points near it. No new crossings appear, and the result is computed
// exactly from the snapped input. So the output region differs from the
// exact answer only within √2·Grid of the input edges, and every output
// vertex is a multiple of Grid. Pieces thinner than the grid may vanish
// and parts that come closer than that may join. Where no rounding is
// needed there is none: input on the grid whose edges cross only at grid
// points, or not at all, gives the exact answer.
//
// Each polygon of the result is one connected piece of the region:
// polygons touch each other only at isolated points, holes touch their
// outer ring or each other at isolated points. Rings start at their
// lowest, then leftmost vertex and polygons are sorted by that vertex,
// so equal inputs give equal outputs on every platform.
//
// Errors: [ErrNonFinite] in an [*InputError] naming the input (0 for
// subject, 1 for clip), ring and vertex; [ErrInvalid] for an unknown op
// or fill rule or a negative grid; [ErrRange] for a grid too small for
// the coordinates, or coordinates beyond 2^1023; [ErrTooLarge] when the input has more vertices than
// MaxVertices (both inputs together), more crossings than
// MaxIntersections or needs more steps than MaxWork.
//
// Experimental: new in 0.3.
func Boolean(op BoolOp, subject, clip RingSet, opt *BoolOptions) (MultiPolygon, error) {
	return boolean("Boolean", op, subject, clip, opt)
}

// Union returns the region in a or b. It is Boolean(OpUnion,
// a.RingSet(), b.RingSet(), opt). The polygons of a may overlap each
// other, and so may those of b, but each polygon must be valid by itself
// (see [MultiPolygon.RingSet]). The same holds for [Intersection],
// [Difference] and [Xor].
//
// Experimental: new in 0.3.
func Union(a, b MultiPolygon, opt *BoolOptions) (MultiPolygon, error) {
	return boolean("Union", OpUnion, a.RingSet(), b.RingSet(), opt)
}

// Intersection returns the region in both a and b; see [Boolean].
//
// Experimental: new in 0.3.
func Intersection(a, b MultiPolygon, opt *BoolOptions) (MultiPolygon, error) {
	return boolean("Intersection", OpIntersection, a.RingSet(), b.RingSet(), opt)
}

// Difference returns the region in a and not in b; see [Boolean].
//
// Experimental: new in 0.3.
func Difference(a, b MultiPolygon, opt *BoolOptions) (MultiPolygon, error) {
	return boolean("Difference", OpDifference, a.RingSet(), b.RingSet(), opt)
}

// Xor returns the region in exactly one of a and b; see [Boolean].
//
// Experimental: new in 0.3.
func Xor(a, b MultiPolygon, opt *BoolOptions) (MultiPolygon, error) {
	return boolean("Xor", OpXor, a.RingSet(), b.RingSet(), opt)
}

// UnionAll merges polygons that may overlap into one valid
// MultiPolygon; see [Boolean]. Each polygon must be valid by itself: an
// invalid one can take area away from the others (see
// [MultiPolygon.RingSet], which also says how to repair it).
//
// Experimental: new in 0.3.
func UnionAll(polys []Polygon, opt *BoolOptions) (MultiPolygon, error) {
	return boolean("UnionAll", OpUnion, MultiPolygon(polys).RingSet(), RingSet{}, opt)
}

// Clean turns rings under a fill rule into valid polygons: it removes
// self-intersections, spikes, overlaps, repeated points and parts
// thinner than the grid. It is Boolean(OpUnion, rs, RingSet{}, opt).
// Rings that are already valid and on the grid keep their shape exactly,
// so cleaning a result again on the same Grid does not change it; only
// repeated vertices and vertices in the middle of a straight edge go. A
// ring that crosses itself off the grid moves by up to √2·Grid near its
// edges; see [BoolOptions] about a coarse Grid.
//
// To repair a Polygon that fails [Polygon.Validate], use
// Clean(MultiPolygon{p}.RingSet(), nil), which drops loops that turn
// against the rest of their ring, or Clean with NonZero or EvenOdd to
// read the rings as an SVG path would.
//
// Experimental: new in 0.3.
func Clean(rs RingSet, opt *BoolOptions) (MultiPolygon, error) {
	return boolean("Clean", OpUnion, rs, RingSet{}, opt)
}

func boolean(name string, op BoolOp, subject, clip RingSet, opt *BoolOptions) (MultiPolygon, error) {
	if op > OpXor {
		return nil, fmt.Errorf("geom: %s: unknown operation %v: %w", name, op, ErrInvalid)
	}
	e, err := newEngine(name, opt.limits(), subject, clip)
	if err != nil {
		return nil, err
	}
	g, err := chooseGrid(name, e.maxAbs, opt.grid())
	if err != nil {
		return nil, err
	}
	for k, rs := range [2]RingSet{subject, clip} {
		for _, r := range rs.Rings {
			e.addRing(r, g, k)
		}
	}
	return e.run(func(s, c int32) bool {
		return op.apply(subject.Rule.filled(int(s)), clip.Rule.filled(int(c)))
	}, g)
}

// engine holds one run of the snapping engine.
type engine struct {
	name   string
	lim    Limits
	w      *budget
	maxAbs float64
	segs   []iseg
}

// newEngine checks the inputs (rules, size, finiteness) and finds the
// largest |coordinate|.
func newEngine(name string, lim Limits, in ...RingSet) (*engine, error) {
	e := &engine{name: name, lim: lim, w: newBudget(name, lim)}
	total := 0
	for k, rs := range in {
		if rs.Rule > Negative {
			return nil, fmt.Errorf("geom: %s: unknown fill rule %v: %w", name, rs.Rule, ErrInvalid)
		}
		for i, r := range rs.Rings {
			total += len(r)
			if total > lim.maxVertices() {
				return nil, fmt.Errorf("geom: %s: more than %d vertices: %w", name, lim.maxVertices(), ErrTooLarge)
			}
			for j, p := range r {
				if !p.IsFinite() {
					return nil, &InputError{Op: name, Input: k, Ring: i, Vertex: j, Err: ErrNonFinite}
				}
				e.maxAbs = max(e.maxAbs, math.Abs(p.X), math.Abs(p.Y))
			}
		}
	}
	return e, nil
}

// addRing snaps r to the grid and adds its edges as input k.
func (e *engine) addRing(r Ring, g float64, k int) {
	if len(r) < 2 {
		return
	}
	first := toGrid(r[0], g)
	prev := first
	for _, p := range r[1:] {
		q := toGrid(p, g)
		e.segs = addEdge(e.segs, prev, q, k)
		prev = q
	}
	e.segs = addEdge(e.segs, prev, first, k)
}

// run snaps the segments, finds the windings and assembles the edges
// that separate filled from unfilled under in.
func (e *engine) run(in func(s, c int32) bool, g float64) (MultiPolygon, error) {
	fs, err := snapRound(e.segs, e.lim, e.w, nil)
	if err != nil {
		return nil, err
	}
	below, err := windFrags(fs, e.w)
	if err != nil {
		return nil, err
	}
	var es []dedge
	for i, f := range fs {
		b := below[i]
		a := [2]int32{b[0] + f.d[0], b[1] + f.d[1]}
		fb, fa := in(b[0], b[1]), in(a[0], a[1])
		switch {
		case fa && !fb:
			es = append(es, dedge{f.a, f.b})
		case fb && !fa:
			es = append(es, dedge{f.b, f.a})
		}
	}
	mp, err := assemble(es, e.w)
	if err != nil {
		return nil, err
	}
	for i := range mp {
		scale := func(r Ring) {
			for j := range r {
				r[j] = fromGrid(r[j], g)
			}
		}
		scale(mp[i].Outer)
		for _, h := range mp[i].Holes {
			scale(h)
		}
	}
	return mp, nil
}
