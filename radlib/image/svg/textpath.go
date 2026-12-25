package svg

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
)

// flowPath is the path a <textPath> lays its characters along.
type flowPath struct {
	*flowGeom
	start float64 // startOffset, in user units along the path
}

// flowGeom is a text path as a polyline with the length run so far at
// each segment. It is shared by the textPaths that use the same shape
// or path data.
type flowGeom struct {
	segs   []flowSeg
	length float64
}

type flowSeg struct {
	a, b gfx.Point
	cum  float64 // path length before a
	len  float64
	// A piece of a curve: the curve's points (3 for a quadratic, 4 for
	// a cubic, else none) and the piece's parameter range, so that
	// positions and directions come from the curve itself.
	ctl    [4]gfx.Point
	n      int
	t0, t1 float64
}

// flowKey identifies a shape's text path geometry.
type flowKey struct {
	e     *Element
	vp    gfx.Rect
	right bool // side="right": backwards
}

// maxFlowSegs bounds the polyline segments of a document's text paths.
const maxFlowSegs = 1 << 20

// newFlowGeom flattens p, curves into 64 lines each, using at most
// budget segments.
func newFlowGeom(p *gfx.Path, budget int) *flowGeom {
	fp := &flowGeom{}
	var cur, start gfx.Point
	add := func(q gfx.Point, curve flowSeg) {
		if len(fp.segs) >= budget {
			return
		}
		l := math.Hypot(q.X-cur.X, q.Y-cur.Y)
		if !math.IsNaN(l) && !math.IsInf(l, 0) {
			curve.a, curve.b, curve.cum, curve.len = cur, q, fp.length, l
			// Zero-length segments have no direction and are skipped on
			// lookup; only a path made of nothing else keeps one.
			switch {
			case len(fp.segs) == 1 && fp.segs[0].len == 0:
				fp.segs[0] = curve
			case l == 0 && len(fp.segs) > 0:
			default:
				fp.segs = append(fp.segs, curve)
			}
			fp.length += l
		}
		cur = q
	}
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo:
			cur, start = pts[0], pts[0]
		case gfx.PathLineTo:
			add(pts[0], flowSeg{})
		case gfx.PathQuadTo, gfx.PathCubicTo:
			const n = 64
			p0 := cur
			cv := flowSeg{n: len(pts) + 1}
			cv.ctl[0] = p0
			copy(cv.ctl[1:], pts)
			for i := 1; i <= n; i++ {
				t := float64(i) / n
				u := 1 - t
				var q gfx.Point
				if op == gfx.PathQuadTo {
					q = gfx.Point{X: u*u*p0.X + 2*u*t*pts[0].X + t*t*pts[1].X, Y: u*u*p0.Y + 2*u*t*pts[0].Y + t*t*pts[1].Y}
				} else {
					q = gfx.Point{
						X: u*u*u*p0.X + 3*u*u*t*pts[0].X + 3*u*t*t*pts[1].X + t*t*t*pts[2].X,
						Y: u*u*u*p0.Y + 3*u*u*t*pts[0].Y + 3*u*t*t*pts[1].Y + t*t*t*pts[2].Y,
					}
				}
				cv.t0, cv.t1 = float64(i-1)/n, t
				add(q, cv)
			}
		case gfx.PathClose:
			add(start, flowSeg{})
		}
	})
	return fp
}

// at returns the point and the direction in degrees at distance d
// along the path; ok is false off the path.
func (fp *flowGeom) at(d float64) (x, y, angle float64, ok bool) {
	if !(d >= 0) || d > fp.length || len(fp.segs) == 0 {
		return 0, 0, 0, false
	}
	i := sort.Search(len(fp.segs), func(i int) bool { return fp.segs[i].cum+fp.segs[i].len >= d })
	if i == len(fp.segs) {
		i--
	}
	// Skip zero-length segments, which have no direction.
	for i < len(fp.segs)-1 && fp.segs[i].len == 0 {
		i++
	}
	s := fp.segs[i]
	t := 0.0
	if s.len > 0 {
		t = math.Max(0, math.Min(1, (d-s.cum)/s.len))
	}
	if s.n == 0 {
		x = s.a.X + (s.b.X-s.a.X)*t
		y = s.a.Y + (s.b.Y-s.a.Y)*t
		angle = math.Atan2(s.b.Y-s.a.Y, s.b.X-s.a.X) * 180 / math.Pi
		return x, y, angle, true
	}
	u := s.t0 + (s.t1-s.t0)*t
	pt, dv := s.eval(u)
	if dv.X == 0 && dv.Y == 0 {
		dv = gfx.Point{X: s.b.X - s.a.X, Y: s.b.Y - s.a.Y}
	}
	return pt.X, pt.Y, math.Atan2(dv.Y, dv.X) * 180 / math.Pi, true
}

// eval returns the curve's point and derivative at t.
func (s *flowSeg) eval(t float64) (pt, d gfx.Point) {
	c := s.ctl
	v := 1 - t
	if s.n == 3 {
		pt = gfx.Point{X: v*v*c[0].X + 2*v*t*c[1].X + t*t*c[2].X, Y: v*v*c[0].Y + 2*v*t*c[1].Y + t*t*c[2].Y}
		d = gfx.Point{X: 2*v*(c[1].X-c[0].X) + 2*t*(c[2].X-c[1].X), Y: 2*v*(c[1].Y-c[0].Y) + 2*t*(c[2].Y-c[1].Y)}
		return
	}
	pt = gfx.Point{
		X: v*v*v*c[0].X + 3*v*v*t*c[1].X + 3*v*t*t*c[2].X + t*t*t*c[3].X,
		Y: v*v*v*c[0].Y + 3*v*v*t*c[1].Y + 3*v*t*t*c[2].Y + t*t*t*c[3].Y,
	}
	d = gfx.Point{
		X: 3*v*v*(c[1].X-c[0].X) + 6*v*t*(c[2].X-c[1].X) + 3*t*t*(c[3].X-c[2].X),
		Y: 3*v*v*(c[1].Y-c[0].Y) + 6*v*t*(c[2].Y-c[1].Y) + 3*t*t*(c[3].Y-c[2].Y),
	}
	return
}

// flowGeom flattens a text path within the document's budget.
func (c *conv) flowGeom(p *gfx.Path) *flowGeom {
	tc := c.textCache()
	g := newFlowGeom(p, maxFlowSegs-tc.flowSegs)
	tc.flowSegs += len(g.segs)
	return g
}

// reversePath is a path drawn backwards from its last point.
func reversePath(p *gfx.Path) *gfx.Path {
	type step struct {
		op  gfx.PathOp
		pts [4]gfx.Point // from the start to the end
		n   int
	}
	var subs [][]step
	var cur, start gfx.Point
	add := func(op gfx.PathOp, pts ...gfx.Point) {
		s := step{op: op, n: len(pts) + 1}
		s.pts[0] = cur
		copy(s.pts[1:], pts)
		if len(subs) == 0 {
			subs = append(subs, nil)
		}
		subs[len(subs)-1] = append(subs[len(subs)-1], s)
		cur = pts[len(pts)-1]
	}
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo:
			cur, start = pts[0], pts[0]
			subs = append(subs, nil)
		case gfx.PathClose:
			if cur != start {
				add(gfx.PathLineTo, start)
			}
		default:
			add(op, pts...)
		}
	})
	r := gfx.NewPath()
	for i := len(subs) - 1; i >= 0; i-- {
		sub := subs[i]
		for j := len(sub) - 1; j >= 0; j-- {
			s := sub[j]
			if j == len(sub)-1 {
				r.MoveTo(s.pts[s.n-1].X, s.pts[s.n-1].Y)
			}
			switch q := s.pts; s.op {
			case gfx.PathLineTo:
				r.LineTo(q[0].X, q[0].Y)
			case gfx.PathQuadTo:
				r.QuadTo(q[1].X, q[1].Y, q[0].X, q[0].Y)
			case gfx.PathCubicTo:
				r.CubicTo(q[2].X, q[2].Y, q[1].X, q[1].Y, q[0].X, q[0].Y)
			}
		}
	}
	return r
}

// textPathFlow resolves a <textPath>'s path: the SVG 2 path attribute,
// else the shape that href names, with that shape's transform. With
// side="right" the path runs backwards, which puts the text on its other
// side. It
// reports false for a textPath with no usable path, whose characters
// are then not drawn.
func (c *conv) textPathFlow(el textEl) (*flowPath, bool) {
	tc := c.textCache()
	var geom *flowGeom
	author := math.NaN()
	side, _ := el.e.attr("side")
	right := strings.TrimSpace(side) == "right"
	flow := func(p *gfx.Path) *flowGeom {
		if right {
			p = reversePath(p)
		}
		return c.flowGeom(p)
	}
	if v, ok := el.e.attr("path"); ok {
		k := v
		if right {
			k = "right " + v
		}
		if g, ok := tc.flowByData[k]; ok {
			geom = g
		} else if q, _ := ParsePathData(v); q != nil && !q.Empty() {
			geom = flow(q)
			tc.flowByData[k] = geom
		}
	}
	if geom == nil {
		href, ok := el.e.href()
		if !ok {
			return nil, false
		}
		ref := c.lookup(href)
		if ref == nil || ref.Space != NS || c.active[ref] {
			return nil, false
		}
		switch ref.Name {
		case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon":
		default:
			return nil, false
		}
		// Percentages in the shape depend on the viewport.
		fk := flowKey{ref, c.viewport(), right}
		g, ok := tc.flowByElem[fk]
		if !ok {
			rs := c.docStyle(ref)
			if p := c.shapePath(ref, rs); p != nil && !p.Empty() {
				if m := c.transform(ref, rs); m != gfx.Identity {
					p = p.Clone().Transform(m)
				}
				g = flow(p)
			}
			tc.flowByElem[fk] = g
		}
		geom = g
		if v, ok := ref.attr("pathLength"); ok {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && f >= 0 && !math.IsInf(f, 0) {
				author = f
			}
		}
	}
	if geom == nil || len(geom.segs) == 0 {
		return nil, false
	}
	fp := &flowPath{flowGeom: geom}
	if v, ok := el.e.attr("startOffset"); ok {
		vs := css.TrimWhitespace(css.ParseComponentValues(v))
		if len(vs) == 1 && vs[0].Type == css.Percentage {
			fp.start = fp.length * vs[0].Num / 100
		} else if off, ok := c.attrLength(v, el.s, axisX); ok && !math.IsNaN(off) && !math.IsInf(off, 0) {
			switch {
			case math.IsNaN(author):
				fp.start = off
			case author > 0:
				fp.start = off * fp.length / author
			case off != 0:
				// A zero pathLength makes any other offset infinite.
				fp.start = math.Copysign(math.MaxFloat32, off)
			}
		}
	}
	return fp, true
}
