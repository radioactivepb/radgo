package geom

// SegKind is the kind of a [PathSeg].
type SegKind uint8

// Segment kinds.
const (
	SegLine  SegKind = iota // straight line to P1
	SegQuad                 // quadratic Bézier: control P1, end P2
	SegCubic                // cubic Bézier: controls P1, P2, end P3
)

// PathSeg is one piece of a [Subpath], starting where the previous piece
// (or the subpath's Start) ended. Which points are used depends on Kind;
// unused points are ignored. The zero value is a line to the origin.
type PathSeg struct {
	Kind       SegKind
	P1, P2, P3 Point
}

// End returns the end point of s: P1, P2 or P3 by Kind.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (s PathSeg) End() Point { panic(unimplemented) }

// Subpath is a connected sequence of segments starting at Start. When
// Closed is true a straight segment from the last end point back to Start
// is implied. The zero value is an empty open subpath at the origin.
type Subpath struct {
	Start  Point
	Segs   []PathSeg
	Closed bool
}

// Path is a shape made of subpaths, such as one SVG path element, one PDF
// path or one glyph outline. It is plain data: build it with append or
// the helper methods, and read it field by field. Arcs are stored as
// cubics (use [Path.ArcTo]). The zero value (nil) is the empty path.
//
// image/gfx's Path converts by walking it:
//
//	var p geom.Path
//	gp.Walk(func(op gfx.PathOp, pts []gfx.Point) { /* MoveTo, LineTo, ... */ })
type Path []Subpath

// MoveTo returns p with a new open subpath starting at pt.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) MoveTo(pt Point) Path { panic(unimplemented) }

// LineTo returns p with a straight segment to pt appended to the last
// subpath (starting one at the origin if p is empty).
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) LineTo(pt Point) Path { panic(unimplemented) }

// QuadTo returns p with a quadratic Bézier appended to the last subpath.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) QuadTo(ctrl, end Point) Path { panic(unimplemented) }

// CubicTo returns p with a cubic Bézier appended to the last subpath.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) CubicTo(c1, c2, end Point) Path { panic(unimplemented) }

// ArcTo returns p with the arc a appended to the last subpath as cubics
// within tol (see [Arc.Cubics]), preceded by a straight segment from the
// current point to the arc's start if they differ.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) ArcTo(a Arc, tol float64) Path { panic(unimplemented) }

// Close returns p with the last subpath marked closed.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) Close() Path { panic(unimplemented) }

// Bounds returns the tight bounding box of every segment, or EmptyRect.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) Bounds() Rect { panic(unimplemented) }

// Transform returns a new path with every point transformed by m.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) Transform(m Affine) Path { panic(unimplemented) }

// Flatten returns p as straight segments within tol: closed subpaths as
// rings, open subpaths as polylines. Bad tolerances are handled as in
// [QuadBez.Flatten]. Subpaths with no segments are dropped. The rings are
// suitable for [LocateRings] and [Resolve] with the path's fill rule.
//
// Not implemented yet: it panics with "geom: unimplemented".
func (p Path) Flatten(tol float64) (rings []Ring, open []Polyline) { panic(unimplemented) }
