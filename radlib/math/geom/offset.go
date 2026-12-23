package geom

import (
	"fmt"
	"math"
	"strconv"
)

// JoinStyle is the shape [OffsetPolygons] and [OffsetPolylines] give a
// corner on the side the outline grows away from.
//
// Experimental: new in 0.3.
type JoinStyle uint8

// Join styles. The names match image/gfx's Join; JoinSquare is
// Clipper2's square join.
//
// Experimental: new in 0.3.
const (
	JoinMiter  JoinStyle = iota // sharp corner, squared past MiterLimit
	JoinRound                   // circular arc around the vertex
	JoinBevel                   // straight cut between the two offset edges
	JoinSquare                  // straight cut at distance |delta| from the vertex
)

// String returns "miter", "round", "bevel" or "square", or
// "JoinStyle(n)" for an unknown value.
//
// Experimental: new in 0.3.
func (j JoinStyle) String() string {
	switch j {
	case JoinMiter:
		return "miter"
	case JoinRound:
		return "round"
	case JoinBevel:
		return "bevel"
	case JoinSquare:
		return "square"
	}
	return "JoinStyle(" + strconv.Itoa(int(j)) + ")"
}

// EndStyle is the shape [OffsetPolylines] gives the ends of a line.
//
// Experimental: new in 0.3.
type EndStyle uint8

// End styles. The first three match image/gfx's Cap.
//
// Experimental: new in 0.3.
const (
	EndButt   EndStyle = iota // cut square at the end point
	EndSquare                 // cut square |delta| past the end point
	EndRound                  // half circle around the end point
	EndJoined                 // no ends: the line is closed, both sides offset
)

// String returns "butt", "square", "round" or "joined", or
// "EndStyle(n)" for an unknown value.
//
// Experimental: new in 0.3.
func (e EndStyle) String() string {
	switch e {
	case EndButt:
		return "butt"
	case EndSquare:
		return "square"
	case EndRound:
		return "round"
	case EndJoined:
		return "joined"
	}
	return "EndStyle(" + strconv.Itoa(int(e)) + ")"
}

// OffsetOptions configures [OffsetPolygons] and [OffsetPolylines]. The
// zero value is ready to use.
//
// Experimental: new in 0.3.
type OffsetOptions struct {
	// BoolOptions sets the limits and the snap grid of the final union.
	// The raw outlines, with every point of every round join, count
	// against MaxVertices.
	BoolOptions

	// Join is the corner style.
	Join JoinStyle

	// MiterLimit is the farthest a miter tip may lie from its vertex,
	// in multiples of |delta| (image/gfx's meaning); past it the corner
	// becomes a square join, as in Clipper2. Zero means 2, Clipper2's
	// default; values below 1 act as 1 and values above 1000 as 1000.
	// A corner that turns back on itself always gets a square join.
	MiterLimit float64

	// Tolerance is the most a round join or end may differ from the
	// true circular arc, in coordinate units. Zero means |delta|/1000,
	// and it is never below the snap grid. Arcs are split in halves
	// until they are within it, so they may have up to twice the points
	// strictly needed. A tolerance that takes more points than
	// MaxVertices fails with ErrTooLarge; with the default limits that
	// is one below about 2e-11·|delta|.
	Tolerance float64
}

// OffsetPolygons grows mp by delta, or shrinks it for a negative delta,
// and returns a valid MultiPolygon. Every boundary moves outward by
// delta (holes shrink when the polygon grows). Corners on the outer
// side of the move get opt.Join; the others stay sharp. A shrink may
// return an empty result with a nil error. delta 0 is
// Clean(mp.RingSet(), opt.BoolOptions).
//
// mp should be valid; rings are read under the Positive rule as
// [MultiPolygon.RingSet] gives them, and rings with zero area are
// ignored. With JoinRound the result is, within Tolerance plus
// √2·Grid, the set of points within delta of mp (for a shrink, the
// points of mp at least |delta| from its boundary). The method is
// Clipper2's: offset each edge, join at the corners, route concave
// corners through the vertex, and union the raw rings under Positive.
//
// Errors: as for [Boolean], plus [ErrNonFinite] for a NaN or infinite
// delta, MiterLimit or Tolerance, [ErrInvalid] for an unknown join or a
// negative MiterLimit or Tolerance, and [ErrRange] when the offset
// reaches beyond the float64 range.
//
// Experimental: new in 0.3.
func OffsetPolygons(mp MultiPolygon, delta float64, opt *OffsetOptions) (MultiPolygon, error) {
	const name = "OffsetPolygons"
	o, err := newOffsetter(name, mp.Rings(), delta, opt)
	if err != nil {
		return nil, err
	}
	if delta == 0 {
		return boolean(name, OpUnion, mp.RingSet(), RingSet{}, &o.opt.BoolOptions)
	}
	var raw []Ring
	for _, r := range mp.RingSet().Rings {
		pts := dedupeOpen(r, true)
		if len(pts) < 3 || areaSign(pts) == 0 {
			continue
		}
		if raw, err = o.outline(raw, pts, nil); err != nil {
			return nil, err
		}
	}
	return o.union(raw)
}

// OffsetPolylines returns the area within delta of the lines (delta is
// half the width), with ends shaped by end and corners by opt.Join, as
// a valid MultiPolygon. With EndJoined each line is read as closed and
// the band on both sides of it is returned. A delta of 0 gives an empty
// result. A single point gives a circle (EndRound, or EndJoined with
// JoinRound), an axis-aligned square (EndSquare, or EndJoined with
// another join) or nothing (EndButt).
//
// With JoinRound and EndRound the result is, within Tolerance plus
// √2·Grid, the set of points within delta of the lines.
//
// Errors: as for [OffsetPolygons], plus [ErrInvalid] for a negative
// delta or an unknown end style.
//
// Experimental: new in 0.3.
func OffsetPolylines(lines []Polyline, delta float64, end EndStyle, opt *OffsetOptions) (MultiPolygon, error) {
	const name = "OffsetPolylines"
	rings := make([]Ring, len(lines))
	for i, l := range lines {
		rings[i] = Ring(l)
	}
	o, err := newOffsetter(name, rings, delta, opt)
	if err != nil {
		return nil, err
	}
	if delta < 0 {
		return nil, fmt.Errorf("geom: %s: delta %v is negative: %w", name, delta, ErrInvalid)
	}
	if end > EndJoined {
		return nil, fmt.Errorf("geom: %s: unknown end style %v: %w", name, end, ErrInvalid)
	}
	if delta == 0 {
		return nil, nil
	}
	var raw []Ring
	for _, l := range lines {
		closed := end == EndJoined
		pts := dedupeOpen(Ring(l), closed)
		switch {
		case len(pts) == 0:
			continue
		case len(pts) == 1:
			e := end
			if e == EndJoined {
				e = EndSquare
				if o.opt.Join == JoinRound {
					e = EndRound
				}
			}
			if e != EndButt {
				r := o.point(pts[0], e)
				if err := o.count(len(r)); err != nil {
					return nil, err
				}
				o.nv += len(r)
				raw = append(raw, r)
			}
			continue
		case closed:
			// Both sides: the ring and its reverse, each offset to its
			// right; the inner one turns the other way and cancels.
			if raw, err = o.outline(raw, pts, nil); err != nil {
				return nil, err
			}
			if raw, err = o.outline(raw, Ring(pts).Reverse(), nil); err != nil {
				return nil, err
			}
			continue
		}
		// Open: walk the line forward and back; the two turning points
		// get the end style.
		n := len(pts)
		loop := make(Ring, 0, 2*n-2)
		loop = append(loop, pts...)
		for i := n - 2; i >= 1; i-- {
			loop = append(loop, pts[i])
		}
		e := end
		if raw, err = o.outline(raw, loop, func(i int) (EndStyle, bool) {
			return e, i == 0 || i == n-1
		}); err != nil {
			return nil, err
		}
	}
	return o.union(raw)
}

// union returns the area the raw outlines enclose.
func (o *offsetter) union(raw []Ring) (MultiPolygon, error) {
	for _, r := range raw {
		if !ringIsFinite(r) {
			return nil, fmt.Errorf("geom: %s: the offset by %v overflows: %w", o.name, o.delta, ErrRange)
		}
	}
	return boolean(o.name, OpUnion, RingSet{Rings: raw, Rule: Positive}, RingSet{}, &o.opt.BoolOptions)
}

func ringIsFinite(r Ring) bool {
	for _, p := range r {
		if !p.IsFinite() {
			return false
		}
	}
	return true
}

// dedupeOpen removes consecutive repeated points, and for a closed ring
// also a last point equal to the first.
func dedupeOpen(r Ring, closed bool) Ring {
	var out Ring
	for _, q := range r {
		if len(out) == 0 || out[len(out)-1] != q {
			out = append(out, q)
		}
	}
	if closed {
		for len(out) > 1 && out[len(out)-1] == out[0] {
			out = out[:len(out)-1]
		}
	}
	return out
}

// offsetter builds raw offset outlines. All arithmetic is plain float64
// with every product wrapped in float64(), so that no platform fuses a
// multiply and an add, and with no trigonometry (arcs are bisected with
// square roots, which are exactly rounded everywhere): the raw outline,
// and with it the result, is the same on every platform.
type offsetter struct {
	opt   OffsetOptions
	delta float64
	tol   float64
	limit float64 // 1 + cos θ at or above which a miter is kept: 2/MiterLimit²
	nv    int     // raw vertices so far
	lim   Limits
	name  string
}

func newOffsetter(name string, rings []Ring, delta float64, opt *OffsetOptions) (*offsetter, error) {
	o := &offsetter{name: name, delta: delta}
	if opt != nil {
		o.opt = *opt
	}
	o.lim = o.opt.Limits
	total := 0
	m := 0.0
	for i, r := range rings {
		total += len(r)
		if total > o.lim.maxVertices() {
			return nil, fmt.Errorf("geom: %s: more than %d vertices: %w", name, o.lim.maxVertices(), ErrTooLarge)
		}
		for j, p := range r {
			if !p.IsFinite() {
				return nil, &InputError{Op: name, Ring: i, Vertex: j, Err: ErrNonFinite}
			}
			m = max(m, math.Abs(p.X), math.Abs(p.Y))
		}
	}
	for _, v := range []struct {
		n string
		x float64
	}{{"delta", delta}, {"MiterLimit", o.opt.MiterLimit}, {"Tolerance", o.opt.Tolerance}, {"Grid", o.opt.Grid}} {
		if !finite(v.x) {
			return nil, fmt.Errorf("geom: %s: %s %v: %w", name, v.n, v.x, ErrNonFinite)
		}
	}
	if o.opt.MiterLimit < 0 || o.opt.Tolerance < 0 {
		return nil, fmt.Errorf("geom: %s: negative MiterLimit or Tolerance: %w", name, ErrInvalid)
	}
	if o.opt.Join > JoinSquare {
		return nil, fmt.Errorf("geom: %s: unknown join %v: %w", name, o.opt.Join, ErrInvalid)
	}
	ml := o.opt.MiterLimit
	if ml == 0 {
		ml = 2
	}
	ml = min(max(ml, 1), 1000)
	o.limit = 2 / float64(ml*ml)
	ad := math.Abs(delta)
	o.tol = o.opt.Tolerance
	if o.tol == 0 {
		o.tol = ad / 1000
	}
	// The grid the union will use, estimated from the farthest a raw
	// point can lie: a miter tip at MiterLimit·|delta|, or a square
	// corner at √2·|delta|.
	reach := math.Sqrt2
	if o.opt.Join == JoinMiter {
		reach = max(reach, ml)
	}
	if g, err := chooseGrid(name, m+float64(reach*ad), o.opt.Grid); err == nil {
		o.tol = max(o.tol, g)
	} else {
		// The union will refuse the grid. Still keep the tolerance above
		// the rounding of an arc's points.
		o.tol = max(o.tol, float64(m*0x1p-50)+float64(reach*float64(ad*0x1p-50)))
	}
	return o, nil
}

// unit returns v scaled to length 1, or the zero vector for v = 0. It
// scales by a power of two first, so it neither overflows nor
// underflows.
func unit(v Point) Point {
	m := max(math.Abs(v.X), math.Abs(v.Y))
	if m == 0 {
		return Point{}
	}
	_, e := math.Frexp(m)
	x, y := math.Ldexp(v.X, -e), math.Ldexp(v.Y, -e)
	l := math.Sqrt(float64(x*x) + float64(y*y))
	return Point{x / l, y / l}
}

// at returns p + k·v without fusing.
func at(p Point, k float64, v Point) Point {
	return Point{p.X + float64(k*v.X), p.Y + float64(k*v.Y)}
}

func dot(a, b Point) float64 { return float64(a.X*b.X) + float64(a.Y*b.Y) }

// rightNormal is the unit normal on the right of direction u.
func rightNormal(u Point) Point { return Point{u.Y, -u.X} }

// outline appends the raw offset of the closed ring pts (moved to the
// right of its direction by delta; left for a negative delta). cap, when
// not nil, says which vertices are line ends and their style.
func (o *offsetter) outline(raw []Ring, pts Ring, cap func(i int) (EndStyle, bool)) ([]Ring, error) {
	n := len(pts)
	d := o.delta
	out := make(Ring, 0, 2*n)
	for i := range pts {
		p := pts[i]
		prev, next := pts[(i+n-1)%n], pts[(i+1)%n]
		u1, u2 := unit(p.Sub(prev)), unit(next.Sub(p))
		n1, n2 := rightNormal(u1), rightNormal(u2)
		if cap != nil {
			if e, ok := cap(i); ok {
				out = o.end(out, p, n1, u1, e)
				if err := o.count(len(out)); err != nil {
					return nil, err
				}
				continue
			}
		}
		turn := float64(Orient(prev, p, next))
		if d < 0 {
			turn = -turn
		}
		c := dot(n1, n2) // cos of the turn
		switch {
		case turn < 0:
			// Concave: the offset edges overlap; route through p.
			// Clipper2 joins near reversals (c <= -0.999) instead,
			// to limit integer rounding. The grid engine is exact, so
			// the route through p is right at every angle, and a join
			// here would sweep the convex side and add area.
			out = append(out, at(p, d, n1), p, at(p, d, n2))
		case turn == 0 && c > 0:
			out = append(out, at(p, d, n1))
		case c > 0.999 && o.opt.Join != JoinRound:
			out = append(out, o.miter(p, n1, n2))
		default:
			out = o.join(out, p, u1, n1, n2)
		}
		if err := o.count(len(out)); err != nil {
			return nil, err
		}
	}
	o.nv += len(out)
	return append(raw, out), nil
}

func (o *offsetter) count(k int) error {
	if o.nv+k > o.lim.maxVertices() {
		return fmt.Errorf("geom: %s: raw outline has more than %d vertices: %w", o.name, o.lim.maxVertices(), ErrTooLarge)
	}
	return nil
}

// miter returns the tip p + d·(n1+n2)/(1+n1·n2).
func (o *offsetter) miter(p, n1, n2 Point) Point {
	k := o.delta / (1 + dot(n1, n2))
	return Point{p.X + float64(k*(n1.X+n2.X)), p.Y + float64(k*(n1.Y+n2.Y))}
}

// join appends the corner at p between offset edges with normals n1
// and n2 (u1 is the incoming direction), on the side that opens.
func (o *offsetter) join(out Ring, p, u1, n1, n2 Point) Ring {
	d := o.delta
	switch o.opt.Join {
	case JoinBevel:
		return append(out, at(p, d, n1), at(p, d, n2))
	case JoinRound:
		return o.arc(out, p, n1, n2, u1)
	case JoinMiter:
		if 1+dot(n1, n2) >= o.limit {
			return append(out, o.miter(p, n1, n2))
		}
	}
	return o.square(out, p, u1, n1, n2)
}

// square appends a cut perpendicular to the corner's bisector at
// distance |delta| from p.
func (o *offsetter) square(out Ring, p, u1, n1, n2 Point) Ring {
	d := o.delta
	ad := math.Abs(d)
	v := unit(Point{n1.X + n2.X, n1.Y + n2.Y})
	if dot(n1, n2) < -0.999999 || v == (Point{}) {
		v = u1 // a full turn back: cut straight ahead
	} else if d < 0 {
		v = v.Neg()
	}
	// Corner on the first offset edge: p + d·n1 + t·u1 with
	// (d·n1 + t·u1)·v = |d|; the second mirrors it.
	uv := dot(u1, v)
	t := 0.0
	if uv > 1e-12 {
		t = float64(ad*(1-dot(n1, v)*math.Copysign(1, d))) / uv
	}
	c1 := at(at(p, d, n1), t, u1)
	u2 := Point{-n2.Y, n2.X}
	c2 := at(at(p, d, n2), -t, u2)
	return append(out, c1, c2)
}

// arc appends points on the circle of radius |delta| around p from
// p + d·n1 to p + d·n2 the short way (through u1's direction for a full
// half turn), within the tolerance.
func (o *offsetter) arc(out Ring, p, n1, n2, u1 Point) Ring {
	d := o.delta
	a, c := n1, n2
	if d < 0 {
		a, c = a.Neg(), c.Neg()
	}
	ad := math.Abs(d)
	out = append(out, at(p, ad, a))
	if dot(a, c) < -0.999999 {
		// Half a turn: go through the direction of travel.
		out = o.bisect(out, p, ad, a, u1)
		out = append(out, at(p, ad, u1))
		out = o.bisect(out, p, ad, u1, c)
	} else {
		out = o.bisect(out, p, ad, a, c)
	}
	return append(out, at(p, ad, c))
}

// bisect appends the points strictly between unit directions a and c
// (less than half a turn apart) on the circle of radius r around p. It
// stops early once the outline has too many vertices, which count then
// reports.
func (o *offsetter) bisect(out Ring, p Point, r float64, a, c Point) Ring {
	m := unit(Point{a.X + c.X, a.Y + c.Y})
	// The chord a–c is within r·(1 − cos(φ/2)) of the arc, and
	// cos(φ/2) = a·m.
	if o.nv+len(out) > o.lim.maxVertices() || float64(r*(1-dot(a, m))) <= o.tol {
		return out
	}
	out = o.bisect(out, p, r, a, m)
	out = append(out, at(p, r, m))
	return o.bisect(out, p, r, m, c)
}

// end appends the cap at line end p, reached in direction u (n1 is its
// right normal); the outline turns back there.
func (o *offsetter) end(out Ring, p, n1, u Point, e EndStyle) Ring {
	d := math.Abs(o.delta)
	switch e {
	case EndRound:
		return o.arc(out, p, n1, n1.Neg(), u)
	case EndSquare:
		q := at(p, d, u)
		return append(out, at(q, d, n1), at(q, -d, n1))
	}
	return append(out, at(p, d, n1), at(p, -d, n1))
}

// point returns the raw outline of a single point: a circle or a square.
func (o *offsetter) point(p Point, e EndStyle) Ring {
	d := math.Abs(o.delta)
	if e == EndSquare {
		return Ring{{p.X - d, p.Y - d}, {p.X + d, p.Y - d}, {p.X + d, p.Y + d}, {p.X - d, p.Y + d}}
	}
	r := Ring{at(p, d, Point{1, 0})}
	r = o.bisect(r, p, d, Point{1, 0}, Point{0, 1})
	for _, q := range []Point{{0, 1}, {-1, 0}, {0, -1}} {
		r = append(r, at(p, d, q))
		next := Point{-q.Y, q.X}
		r = o.bisect(r, p, d, q, next)
	}
	return r
}
