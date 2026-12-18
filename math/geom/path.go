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

// End returns the end point of s: P1, P2 or P3 by Kind (P1 for an
// unknown Kind).
func (s PathSeg) End() Point {
	switch s.Kind {
	case SegQuad:
		return s.P2
	case SegCubic:
		return s.P3
	}
	return s.P1
}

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
// The helper methods return the extended path and, like append, may
// modify the last subpath of the receiver's backing array: use the
// result, not the old value.
//
// image/gfx's Path converts by walking it:
//
//	var p geom.Path
//	gp.Walk(func(op gfx.PathOp, pts []gfx.Point) { /* MoveTo, LineTo, ... */ })
type Path []Subpath

// MoveTo returns p with a new open subpath starting at pt.
func (p Path) MoveTo(pt Point) Path { return append(p, Subpath{Start: pt}) }

// add appends s to the last subpath. After Close, as in SVG and PDF, it
// starts a new subpath at the closed one's Start.
func (p Path) add(s PathSeg) Path {
	if len(p) == 0 {
		p = append(p, Subpath{})
	} else if last := p[len(p)-1]; last.Closed {
		p = append(p, Subpath{Start: last.Start})
	}
	last := &p[len(p)-1]
	last.Segs = append(last.Segs, s)
	return p
}

// LineTo returns p with a straight segment to pt appended to the last
// subpath (starting one at the origin if p is empty, or at the closed
// subpath's Start if the last subpath is closed).
func (p Path) LineTo(pt Point) Path { return p.add(PathSeg{Kind: SegLine, P1: pt}) }

// QuadTo returns p with a quadratic Bézier appended to the last subpath,
// as LineTo does.
func (p Path) QuadTo(ctrl, end Point) Path {
	return p.add(PathSeg{Kind: SegQuad, P1: ctrl, P2: end})
}

// CubicTo returns p with a cubic Bézier appended to the last subpath,
// as LineTo does.
func (p Path) CubicTo(c1, c2, end Point) Path {
	return p.add(PathSeg{Kind: SegCubic, P1: c1, P2: c2, P3: end})
}

// Current returns the current point: the end point of the last subpath,
// its Start when it has no segments or is closed, or the origin for an
// empty path.
func (p Path) Current() Point {
	if len(p) == 0 {
		return Point{}
	}
	sp := p[len(p)-1]
	if len(sp.Segs) == 0 || sp.Closed {
		return sp.Start
	}
	return sp.Segs[len(sp.Segs)-1].End()
}

// ArcTo returns p with the arc a appended to the last subpath as cubics
// within tol (see [Arc.Cubics]), preceded by a straight segment from the
// current point to the arc's start if they differ. On an empty path the
// arc starts a new subpath at its start point.
func (p Path) ArcTo(a Arc, tol float64) Path {
	cs := a.Cubics(tol, nil)
	if len(cs) == 0 {
		return p
	}
	if len(p) == 0 {
		p = p.MoveTo(cs[0].P0)
	} else if p.Current() != cs[0].P0 {
		p = p.LineTo(cs[0].P0)
	}
	for _, c := range cs {
		p = p.CubicTo(c.P1, c.P2, c.P3)
	}
	return p
}

// Close returns p with the last subpath marked closed. It does nothing
// to an empty path.
func (p Path) Close() Path {
	if len(p) > 0 {
		p[len(p)-1].Closed = true
	}
	return p
}

// Bounds returns the tight bounding box of every segment, or EmptyRect.
// Subpaths with no segments add their Start point.
func (p Path) Bounds() Rect {
	r := EmptyRect
	for _, sp := range p {
		cur := sp.Start
		r = r.Extend(cur)
		for _, s := range sp.Segs {
			switch s.Kind {
			case SegQuad:
				r = r.Union(QuadBez{cur, s.P1, s.P2}.Bounds())
			case SegCubic:
				r = r.Union(CubicBez{cur, s.P1, s.P2, s.P3}.Bounds())
			default:
				r = r.Extend(s.P1)
			}
			cur = s.End()
		}
	}
	return r
}

// Transform returns a new path with every point transformed by m.
func (p Path) Transform(m Affine) Path {
	if p == nil {
		return nil
	}
	out := make(Path, len(p))
	for i, sp := range p {
		segs := make([]PathSeg, len(sp.Segs))
		for j, s := range sp.Segs {
			segs[j] = PathSeg{Kind: s.Kind, P1: m.Apply(s.P1), P2: m.Apply(s.P2), P3: m.Apply(s.P3)}
		}
		out[i] = Subpath{Start: m.Apply(sp.Start), Segs: segs, Closed: sp.Closed}
	}
	return out
}

// Flatten returns p as straight segments within tol: closed subpaths as
// rings, open subpaths as polylines, each starting with its Start point.
// Bad tolerances are handled as in [QuadBez.Flatten]. Subpaths with no
// segments are dropped. The rings are suitable for [LocateRings] with the
// path's fill rule. (A renderer fills open subpaths as if closed; pass
// Ring(open[i]) too for that.)
func (p Path) Flatten(tol float64) (rings []Ring, open []Polyline) {
	for _, sp := range p {
		if len(sp.Segs) == 0 {
			continue
		}
		pts := []Point{sp.Start}
		cur := sp.Start
		for _, s := range sp.Segs {
			switch s.Kind {
			case SegQuad:
				pts = QuadBez{cur, s.P1, s.P2}.Flatten(tol, pts)
			case SegCubic:
				pts = CubicBez{cur, s.P1, s.P2, s.P3}.Flatten(tol, pts)
			default:
				pts = append(pts, s.P1)
			}
			cur = s.End()
		}
		if sp.Closed {
			if len(pts) > 1 && pts[len(pts)-1] == pts[0] {
				pts = pts[:len(pts)-1]
			}
			rings = append(rings, Ring(pts))
		} else {
			open = append(open, Polyline(pts))
		}
	}
	return rings, open
}
