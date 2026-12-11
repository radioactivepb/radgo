package geom

// Polyline is an open chain of straight segments through its points in
// order. It has len−1 segments; fewer than 2 points make an empty
// polyline. Consecutive equal points are allowed and form zero-length
// segments. The zero value (nil) is empty.
//
// Polyline, Ring and []Point have the same underlying type, so they
// convert into each other with ordinary conversions (Ring(pl)).
type Polyline []Point

// Len returns the total length of pl.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (pl Polyline) Len() float64 { panic(unimplemented) }

// Bounds returns the bounding box of pl's points, or EmptyRect.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (pl Polyline) Bounds() Rect { panic(unimplemented) }

// Reverse returns a new polyline with the points in reverse order.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (pl Polyline) Reverse() Polyline { panic(unimplemented) }

// Transform returns a new polyline with every point transformed by m.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (pl Polyline) Transform(m Affine) Polyline { panic(unimplemented) }

// Closest returns the point of pl nearest p, the index i of the segment
// pl[i]→pl[i+1] it lies on and its parameter t on that segment. For a
// single point it returns that point, 0 and 0; for an empty polyline the
// zero Point, −1 and 0.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (pl Polyline) Closest(p Point) (q Point, i int, t float64) { panic(unimplemented) }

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
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Area() float64 { panic(unimplemented) }

// Centroid returns the centre of mass of the area r encloses (weighted by
// winding number), or, when the area is zero, the centroid of its edges;
// for a single point, that point; for an empty ring, the zero Point and
// false.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Centroid() (c Point, ok bool) { panic(unimplemented) }

// Perimeter returns the length of r including the closing segment.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Perimeter() float64 { panic(unimplemented) }

// Bounds returns the bounding box of r's points, or EmptyRect.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Bounds() Rect { panic(unimplemented) }

// Orientation returns the exact turn direction of a simple ring: the
// [Orient] of its lowest (then leftmost) vertex and that vertex's
// neighbours, skipping repeats. For a self-intersecting ring use the sign
// of Area instead. Collinear for rings with fewer than three distinct
// points or with all points on one line.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Orientation() Orientation { panic(unimplemented) }

// Reverse returns a new ring traversed the other way.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Reverse() Ring { panic(unimplemented) }

// Transform returns a new ring with every point transformed by m. A
// mirroring m (negative Det) reverses the orientation.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Transform(m Affine) Ring { panic(unimplemented) }

// Winding returns the winding number of r around p: how many times r
// turns counter-clockwise around p, minus the clockwise turns. onEdge is
// true, and n is 0, when p lies exactly on r. The result is exact (it
// uses only [Orient] and comparisons).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Winding(p Point) (n int, onEdge bool) { panic(unimplemented) }

// Location is where a point lies relative to a region.
type Location int8

// Locations.
const (
	Outside  Location = iota // in the exterior
	Inside                   // in the interior
	Boundary                 // exactly on the boundary
)

// String returns "outside", "inside" or "boundary".
//
// Not implemented yet: it panics with "geom: unimplemented".
func (l Location) String() string { panic(unimplemented) }

// Locate returns where p lies relative to the region r encloses under the
// non-zero rule (for a simple ring, its interior). It is exact; p with a
// non-finite coordinate is Outside.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (r Ring) Locate(p Point) Location { panic(unimplemented) }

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

// String returns "nonzero", "evenodd", "positive" or "negative".
//
// Not implemented yet: it panics with "geom: unimplemented".
func (f FillRule) String() string { panic(unimplemented) }

// LocateRings returns where p lies relative to the region the rings
// enclose together under rule. It is exact. Boundary means p lies on an
// edge of some ring that separates inside from outside; a point on an
// edge with the same fill on both sides (such as an edge shared by two
// adjacent squares under NonZero) reports that fill. An unknown rule
// gives Outside.
//
// Not implemented yet: it panics with "geom: unimplemented".
func LocateRings(p Point, rings []Ring, rule FillRule) Location { panic(unimplemented) }

// Polygon is an area: an outer boundary with zero or more holes. Holes
// may themselves contain islands only as separate Polygons of a
// [MultiPolygon].
//
// A polygon is valid when: Outer and each hole is a simple ring (no
// self-intersections; vertices may repeat consecutively); Outer turns
// counter-clockwise and holes clockwise; every hole lies inside Outer;
// holes do not overlap each other; rings touch each other at most at
// isolated points. Results of the planned stage-2 boolean and offset
// functions (not in this sketch's API yet) will always be valid. Methods
// document what they do with an invalid polygon; [Polygon.Validate]
// checks.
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
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Polygon) Area() float64 { panic(unimplemented) }

// Centroid returns the centre of mass of p, or false when p has no area
// and no points.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Polygon) Centroid() (c Point, ok bool) { panic(unimplemented) }

// Bounds returns the bounding box of Outer, or EmptyRect.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Polygon) Bounds() Rect { panic(unimplemented) }

// Locate returns where q lies relative to p: inside Outer and outside
// every hole is Inside, on any ring is Boundary. Exact.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Polygon) Locate(q Point) Location { panic(unimplemented) }

// Transform returns a new polygon with every ring transformed by m. When
// m mirrors, rings are reversed so that the result keeps the outer
// counter-clockwise, holes clockwise convention.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Polygon) Transform(m Affine) Polygon { panic(unimplemented) }

// Normalize returns a copy of p with Outer counter-clockwise and holes
// clockwise, consecutive duplicate points removed and rings with no area
// dropped. It does not repair self-intersections (the planned stage-2
// boolean operations will).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Polygon) Normalize() Polygon { panic(unimplemented) }

// Validate reports whether p is valid as described on [Polygon]. It
// returns nil, or an [*InputError] wrapping ErrInvalid that names the
// first offending ring and vertex (Ring 0 is Outer, Ring i+1 is Holes[i]),
// or wrapping ErrNonFinite, or ErrTooLarge over the limits. It runs in
// O(n log n) with a sweep line.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (p Polygon) Validate(lim *Limits) error { return errUnimplemented }

// MultiPolygon is a set of polygons that do not overlap (they may touch
// at points). It is the result type of boolean operations and offsets.
// The zero value (nil) is the empty set.
type MultiPolygon []Polygon

// Area returns the total area of mp.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (mp MultiPolygon) Area() float64 { panic(unimplemented) }

// Bounds returns the bounding box of mp, or EmptyRect.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (mp MultiPolygon) Bounds() Rect { panic(unimplemented) }

// Locate returns where q lies relative to the union of mp. Exact.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (mp MultiPolygon) Locate(q Point) Location { panic(unimplemented) }

// Rings returns all rings of mp in order (each polygon's Outer followed
// by its holes), sharing the point slices with mp. Under NonZero or
// EvenOdd they enclose the same region as mp.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (mp MultiPolygon) Rings() []Ring { panic(unimplemented) }

// Transform returns a new multipolygon with every polygon transformed by
// m (see [Polygon.Transform]).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (mp MultiPolygon) Transform(m Affine) MultiPolygon { panic(unimplemented) }
