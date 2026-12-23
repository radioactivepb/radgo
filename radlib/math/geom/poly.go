package geom

import (
	"math"
	"strconv"
)

// Polyline is an open chain of straight segments through its points in
// order. It has len−1 segments; fewer than 2 points make an empty
// polyline. Consecutive equal points are allowed and form zero-length
// segments. The zero value (nil) is empty.
//
// Polyline, Ring and []Point have the same underlying type, so they
// convert into each other with ordinary conversions (Ring(pl)).
type Polyline []Point

// Len returns the total length of pl.
func (pl Polyline) Len() float64 {
	var s float64
	for i := 1; i < len(pl); i++ {
		s += pl[i-1].Dist(pl[i])
	}
	return s
}

// Bounds returns the bounding box of pl's points, or EmptyRect.
func (pl Polyline) Bounds() Rect { return BoundsOf(pl...) }

// Reverse returns a new polyline with the points in reverse order.
func (pl Polyline) Reverse() Polyline { return Polyline(reversed(pl)) }

// Transform returns a new polyline with every point transformed by m.
func (pl Polyline) Transform(m Affine) Polyline { return Polyline(transformed(pl, m)) }

// Closest returns the point of pl nearest p, the index i of the segment
// pl[i]→pl[i+1] it lies on and its parameter t on that segment. For a
// single point it returns that point, 0 and 0; for an empty polyline the
// zero Point, −1 and 0. Ties go to the first segment.
func (pl Polyline) Closest(p Point) (q Point, i int, t float64) {
	switch len(pl) {
	case 0:
		return Point{}, -1, 0
	case 1:
		return pl[0], 0, 0
	}
	best := math.Inf(1)
	for j := 1; j < len(pl); j++ {
		c, u := Segment{pl[j-1], pl[j]}.Closest(p)
		if d := c.Dist(p); d < best {
			best, q, i, t = d, c, j-1, u
		}
	}
	return q, i, t
}

func reversed(s []Point) []Point {
	if s == nil {
		return nil
	}
	out := make([]Point, len(s))
	for i, p := range s {
		out[len(s)-1-i] = p
	}
	return out
}

func transformed(s []Point, m Affine) []Point {
	if s == nil {
		return nil
	}
	out := make([]Point, len(s))
	for i, p := range s {
		out[i] = m.Apply(p)
	}
	return out
}

// Ring is a closed chain of straight segments: its points in order and a
// closing segment from the last point back to the first. The first point
// is not repeated at the end; if it is, the zero-length closing segment is
// harmless. A ring needs 3 points to enclose area. The zero value (nil)
// is an empty ring.
//
// A ring may be traversed either way: counter-clockwise rings (with y up)
// have positive [Ring.Area]. Methods accept self-intersecting rings and
// say what they mean for them.
type Ring []Point

// Area returns the signed area of r by the shoelace formula: positive
// when r turns counter-clockwise, negative when clockwise. For a
// self-intersecting ring it is the integral of the winding number. The
// sum is taken relative to the first vertex with compensated summation,
// so the result is accurate far from the origin. NaN if a coordinate is
// not finite.
func (r Ring) Area() float64 {
	if len(r) < 3 {
		return 0
	}
	o := r[0]
	var k kahan
	for i := 1; i+1 < len(r); i++ {
		k.add(r[i].Sub(o).Cross(r[i+1].Sub(o)))
	}
	return k.sum() / 2
}

// kahan is Neumaier's compensated sum.
type kahan struct{ s, c float64 }

func (k *kahan) add(x float64) {
	t := k.s + x
	if math.Abs(k.s) >= math.Abs(x) {
		k.c += (k.s - t) + x
	} else {
		k.c += (x - t) + k.s
	}
	k.s = t
}

func (k *kahan) sum() float64 { return k.s + k.c }

// Centroid returns the centre of mass of the area r encloses (weighted by
// winding number), or, when the area is zero, the centroid of its edges
// (by length); when every point is the same, that point. For an empty
// ring it returns the zero Point and false; ok is also false when a
// coordinate is not finite.
func (r Ring) Centroid() (c Point, ok bool) {
	if len(r) == 0 {
		return Point{}, false
	}
	for _, p := range r {
		if !p.IsFinite() {
			return Point{}, false
		}
	}
	o := r[0]
	var a, cx, cy kahan
	for i := 1; i+1 < len(r); i++ {
		p, q := r[i].Sub(o), r[i+1].Sub(o)
		w := p.Cross(q)
		a.add(w)
		cx.add(w * (p.X + q.X))
		cy.add(w * (p.Y + q.Y))
	}
	if A := a.sum(); A != 0 {
		return Point{o.X + cx.sum()/(3*A), o.Y + cy.sum()/(3*A)}, true
	}
	// Zero area: length-weighted midpoints of the edges.
	var l, mx, my kahan
	for i := range r {
		p, q := r[i].Sub(o), r[(i+1)%len(r)].Sub(o)
		d := p.Dist(q)
		l.add(d)
		mx.add(d * (p.X + q.X) / 2)
		my.add(d * (p.Y + q.Y) / 2)
	}
	if L := l.sum(); L != 0 {
		return Point{o.X + mx.sum()/L, o.Y + my.sum()/L}, true
	}
	return o, true
}

// Perimeter returns the length of r including the closing segment.
func (r Ring) Perimeter() float64 {
	if len(r) < 2 {
		return 0
	}
	return Polyline(r).Len() + r[len(r)-1].Dist(r[0])
}

// Bounds returns the bounding box of r's points, or EmptyRect.
func (r Ring) Bounds() Rect { return BoundsOf(r...) }

// Orientation returns the exact turn direction of a simple ring: the
// [Orient] of its lowest (then leftmost) vertex and that vertex's
// neighbours, skipping repeats. For a self-intersecting ring use the sign
// of Area instead. Collinear for rings with fewer than three distinct
// points or with all points on one line, and for rings with a
// non-finite coordinate.
func (r Ring) Orientation() Orientation {
	if len(r) < 3 {
		return Collinear
	}
	lo := 0
	for i, p := range r {
		if !p.IsFinite() {
			return Collinear
		}
		if p.Y < r[lo].Y || (p.Y == r[lo].Y && p.X < r[lo].X) {
			lo = i
		}
	}
	v := r[lo]
	n := len(r)
	prev, next := -1, -1
	for k := 1; k < n; k++ {
		if r[(lo-k+n)%n] != v {
			prev = (lo - k + n) % n
			break
		}
	}
	for k := 1; k < n; k++ {
		if r[(lo+k)%n] != v {
			next = (lo + k) % n
			break
		}
	}
	if prev < 0 || r[prev] == r[next] {
		return Collinear
	}
	if o := Orient(r[prev], v, r[next]); o != Collinear {
		return o
	}
	// The extreme vertex is a straight-through point or a spike; fall
	// back to the sign of the area.
	switch a := r.Area(); {
	case a > 0:
		return CounterClockwise
	case a < 0:
		return Clockwise
	}
	return Collinear
}

// Reverse returns a new ring traversed the other way.
func (r Ring) Reverse() Ring { return Ring(reversed(r)) }

// Transform returns a new ring with every point transformed by m. A
// mirroring m (negative Det) reverses the orientation.
func (r Ring) Transform(m Affine) Ring { return Ring(transformed(r, m)) }

// Winding returns the winding number of r around p: how many times r
// turns counter-clockwise around p, minus the clockwise turns. onEdge is
// true, and n is 0, when p lies exactly on r. The result is exact (it
// uses only [Orient] and comparisons). A p or ring vertex with a
// non-finite coordinate gives 0 and false.
func (r Ring) Winding(p Point) (n int, onEdge bool) {
	if !p.IsFinite() {
		return 0, false
	}
	for i := range r {
		a, b := r[i], r[(i+1)%len(r)]
		if !a.IsFinite() {
			return 0, false
		}
		if (Segment{a, b}).Contains(p) {
			return 0, true
		}
		if a.Y <= p.Y {
			if b.Y > p.Y && Orient(a, b, p) == CounterClockwise {
				n++
			}
		} else if b.Y <= p.Y && Orient(a, b, p) == Clockwise {
			n--
		}
	}
	return n, false
}

// Location is where a point lies relative to a region.
type Location int8

// Locations.
const (
	Outside  Location = iota // in the exterior
	Inside                   // in the interior
	Boundary                 // exactly on the boundary
)

// String returns "outside", "inside" or "boundary".
func (l Location) String() string {
	switch l {
	case Inside:
		return "inside"
	case Boundary:
		return "boundary"
	}
	return "outside"
}

// Locate returns where p lies relative to the region r encloses under the
// non-zero rule (for a simple ring, its interior): Boundary when p is
// exactly on one of r's edges. It is exact; a non-finite p, or a ring
// with a non-finite vertex, gives Outside.
func (r Ring) Locate(p Point) Location {
	n, on := r.Winding(p)
	switch {
	case on:
		return Boundary
	case n != 0:
		return Inside
	}
	return Outside
}

// FillRule decides which points are inside a set of possibly overlapping
// or self-intersecting rings, from the sum w of the rings' winding
// numbers around the point.
//
// NonZero and EvenOdd have the same values as image/gfx's FillRule, so
// gfx.FillRule(r) converts those two.
type FillRule uint8

// Fill rules (the four rules of Clipper2).
const (
	NonZero  FillRule = iota // inside when w ≠ 0 (SVG and PDF default)
	EvenOdd                  // inside when w is odd
	Positive                 // inside when w > 0
	Negative                 // inside when w < 0
)

// String returns "nonzero", "evenodd", "positive" or "negative", or
// "FillRule(n)" for an unknown value.
func (f FillRule) String() string {
	switch f {
	case NonZero:
		return "nonzero"
	case EvenOdd:
		return "evenodd"
	case Positive:
		return "positive"
	case Negative:
		return "negative"
	}
	return "FillRule(" + strconv.Itoa(int(f)) + ")"
}

// filled reports whether winding sum w is inside under f.
func (f FillRule) filled(w int) bool {
	switch f {
	case NonZero:
		return w != 0
	case EvenOdd:
		return w%2 != 0
	case Positive:
		return w > 0
	case Negative:
		return w < 0
	}
	return false
}

// LocateRings returns where p lies relative to the region the rings
// enclose together under rule. It is exact. Boundary means p lies
// exactly on an edge of some ring, even an edge with the same fill on
// both sides (such as one shared by two adjacent squares). An unknown
// rule gives Outside for every point not on an edge.
func LocateRings(p Point, rings []Ring, rule FillRule) Location {
	w := 0
	for _, r := range rings {
		n, on := r.Winding(p)
		if on {
			return Boundary
		}
		w += n
	}
	if rule.filled(w) {
		return Inside
	}
	return Outside
}

// Polygon is an area: an outer boundary with zero or more holes. Holes
// may themselves contain islands only as separate Polygons of a
// [MultiPolygon].
//
// A polygon is valid when: Outer and each hole is a simple ring (no
// self-intersections; vertices may repeat consecutively); Outer turns
// counter-clockwise and holes clockwise; every hole lies inside Outer;
// holes do not overlap each other; rings touch each other at most at
// isolated points, where they do not cross, and not in a cycle that
// cuts the interior in two (so the interior is connected).
// [Polygon.Validate] checks these rules exactly. Methods document what
// they do with an invalid polygon.
//
// The zero value is the empty polygon.
type Polygon struct {
	Outer Ring
	Holes []Ring
}

// Area returns the area of p: Outer's area minus the holes' areas,
// using absolute values so that the result does not depend on
// orientation. For an invalid p the result is that formula, not
// necessarily the covered area.
func (p Polygon) Area() float64 {
	a := math.Abs(p.Outer.Area())
	for _, h := range p.Holes {
		a -= math.Abs(h.Area())
	}
	return a
}

// Centroid returns the centre of mass of p (the outer region less the
// holes, by the same formula as Area). When that area is zero it is
// Outer's [Ring.Centroid]. ok is false when Outer has no points or a
// coordinate is not finite.
func (p Polygon) Centroid() (c Point, ok bool) {
	oc, ok := p.Outer.Centroid()
	if !ok {
		return Point{}, false
	}
	a := math.Abs(p.Outer.Area())
	sx, sy := a*oc.X, a*oc.Y
	for _, h := range p.Holes {
		hc, hok := h.Centroid()
		if !hok {
			if len(h) == 0 {
				continue
			}
			return Point{}, false
		}
		ha := math.Abs(h.Area())
		a -= ha
		sx -= ha * hc.X
		sy -= ha * hc.Y
	}
	if a == 0 || !finite(a) {
		return oc, true
	}
	return Point{sx / a, sy / a}, true
}

// Bounds returns the bounding box of Outer, or EmptyRect.
func (p Polygon) Bounds() Rect { return p.Outer.Bounds() }

// Locate returns where q lies relative to p: inside Outer and outside
// every hole is Inside, on any ring is Boundary. Each ring is read under
// the non-zero rule, so orientation does not matter. Exact.
func (p Polygon) Locate(q Point) Location {
	loc := p.Outer.Locate(q)
	if loc != Inside {
		return loc
	}
	for _, h := range p.Holes {
		switch h.Locate(q) {
		case Boundary:
			return Boundary
		case Inside:
			return Outside
		}
	}
	return Inside
}

// Transform returns a new polygon with every ring transformed by m. When
// m mirrors, rings are reversed so that the result keeps each ring's
// orientation.
func (p Polygon) Transform(m Affine) Polygon {
	tr := func(r Ring) Ring {
		r = r.Transform(m)
		if m.Det() < 0 {
			r = r.Reverse()
		}
		return r
	}
	out := Polygon{Outer: tr(p.Outer)}
	if p.Holes != nil {
		out.Holes = make([]Ring, len(p.Holes))
		for i, h := range p.Holes {
			out.Holes[i] = tr(h)
		}
	}
	return out
}

// Normalize returns a copy of p with Outer counter-clockwise and holes
// clockwise (by the sign of their area), consecutive duplicate points
// (and a last point equal to the first) removed and rings with zero or
// non-finite area dropped. If Outer is dropped the result is the empty
// polygon. It does not repair self-intersections.
func (p Polygon) Normalize() Polygon {
	clean := func(r Ring, ccw bool) Ring {
		var out Ring
		for _, q := range r {
			if len(out) == 0 || out[len(out)-1] != q {
				out = append(out, q)
			}
		}
		for len(out) > 1 && out[len(out)-1] == out[0] {
			out = out[:len(out)-1]
		}
		a := out.Area()
		if a == 0 || !finite(a) {
			return nil
		}
		if (a > 0) != ccw {
			out = out.Reverse()
		}
		return out
	}
	outer := clean(p.Outer, true)
	if outer == nil {
		return Polygon{}
	}
	res := Polygon{Outer: outer}
	for _, h := range p.Holes {
		if h = clean(h, false); h != nil {
			res.Holes = append(res.Holes, h)
		}
	}
	return res
}

// MultiPolygon is a set of polygons that do not overlap (they may touch
// at points). The zero value (nil) is the empty set.
type MultiPolygon []Polygon

// Area returns the total area of mp.
func (mp MultiPolygon) Area() float64 {
	var a float64
	for _, p := range mp {
		a += p.Area()
	}
	return a
}

// Bounds returns the bounding box of mp, or EmptyRect.
func (mp MultiPolygon) Bounds() Rect {
	r := EmptyRect
	for _, p := range mp {
		r = r.Union(p.Bounds())
	}
	return r
}

// Locate returns where q lies relative to the union of mp: Boundary if
// it is on the boundary of any polygon, else Inside if it is inside any.
// Exact.
func (mp MultiPolygon) Locate(q Point) Location {
	res := Outside
	for _, p := range mp {
		switch p.Locate(q) {
		case Boundary:
			return Boundary
		case Inside:
			res = Inside
		}
	}
	return res
}

// Rings returns all rings of mp in order (each polygon's Outer followed
// by its holes), sharing the point slices with mp. For a valid mp they
// enclose the same region under NonZero or EvenOdd.
func (mp MultiPolygon) Rings() []Ring {
	var out []Ring
	for _, p := range mp {
		out = append(out, p.Outer)
		out = append(out, p.Holes...)
	}
	return out
}

// Transform returns a new multipolygon with every polygon transformed by
// m (see [Polygon.Transform]).
func (mp MultiPolygon) Transform(m Affine) MultiPolygon {
	if mp == nil {
		return nil
	}
	out := make(MultiPolygon, len(mp))
	for i, p := range mp {
		out[i] = p.Transform(m)
	}
	return out
}
