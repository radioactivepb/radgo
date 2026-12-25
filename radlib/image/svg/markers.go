package svg

import (
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// markers resolves the markers of a path, line, polyline or polygon
// into p.Markers.
func (c *conv) markers(e *Element, s *cascade.Style, p *Path) {
	if c.inClip || !e.is("path", "line", "polyline", "polygon") {
		return
	}
	start := c.markerRef(s, "marker-start")
	mid := c.markerRef(s, "marker-mid")
	end := c.markerRef(s, "marker-end")
	if start == nil && mid == nil && end == nil {
		return
	}
	var segs []segment
	if e.Name == "path" {
		_, segs, _ = parsePath(c.pathData(e, s), true)
	} else {
		segs = lineSegments(p.Data)
	}
	vs := vertices(segs)
	if len(vs) == 0 {
		return
	}
	sw := c.propLength(s, "stroke-width", axisOther, 1)
	g := &Group{Transform: gfx.Identity, Opacity: 1}
	c.inContext(&paintContext{path: p, s: s}, func() *Group {
		for i, v := range vs {
			m, which := mid, "mid"
			switch {
			case i == 0:
				m, which = start, "start"
			case i == len(vs)-1:
				m, which = end, "end"
			}
			if m != nil {
				c.marker(m, v, which == "start", sw, g)
			}
		}
		return g
	}, nil)
	if len(g.Children) > 0 {
		p.Markers = g
		if ident(s, "vector-effect") == "non-scaling-stroke" {
			// Also without a stroke, since its width is the markers' size.
			p.fixedStroke, c.fixedStrokes = true, true
		}
	}
}

// markerRef returns the <marker> element a marker property names.
func (c *conv) markerRef(s *cascade.Style, prop string) *Element {
	ref, ok := refURL(css.TrimWhitespace(s.Value(prop)))
	if !ok {
		return nil
	}
	m := c.lookup(ref)
	if m == nil || !m.is("marker") {
		return nil
	}
	return m
}

// A vertex is where a marker goes: a point with the directions of the
// path coming in and going out, in radians (NaN when there is none).
type vertex struct {
	pt      gfx.Point
	in, out float64
}

// lineSegments lists the segments of a path made of lines.
func lineSegments(p *gfx.Path) []segment {
	var segs []segment
	var cur, start gfx.Point
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo:
			cur, start = pts[0], pts[0]
			segs = append(segs, segment{'M', cur, cur, cur, cur})
		case gfx.PathLineTo:
			q := pts[0]
			segs = append(segs, segment{'C', cur, q, cur, q})
			cur = q
		case gfx.PathClose:
			segs = append(segs, segment{'Z', cur, start, cur, start})
			cur = start
		}
	})
	return segs
}

// startDir is the direction of a segment at its start; endDir at its
// end. Both are NaN for a segment of zero length.
func (s segment) startDir() float64 {
	for _, q := range [...]gfx.Point{s.p1, s.p2, s.p3} {
		if q != s.p0 {
			return math.Atan2(q.Y-s.p0.Y, q.X-s.p0.X)
		}
	}
	return math.NaN()
}

func (s segment) endDir() float64 {
	for _, q := range [...]gfx.Point{s.p2, s.p1, s.p0} {
		if q != s.p3 {
			return math.Atan2(s.p3.Y-q.Y, s.p3.X-q.X)
		}
	}
	return math.NaN()
}

// vertices lists a path's vertices with their directions (SVG 2
// "Path directionality"): the start of each subpath, the end of each
// segment, and the end of a closepath.
func vertices(segs []segment) []vertex {
	var vs []vertex
	for i := 0; i < len(segs); {
		if segs[i].kind != 'M' {
			i++
			continue
		}
		// One subpath: a moveto and the segments up to the next.
		j := i + 1
		for j < len(segs) && segs[j].kind != 'M' {
			j++
		}
		sub := segs[i+1 : j]
		first := len(vs)
		vs = append(vs, vertex{pt: segs[i].p0, in: math.NaN(), out: math.NaN()})
		for k, sg := range sub {
			vs[len(vs)-1].out = sg.startDir()
			vs = append(vs, vertex{pt: sg.p3, in: sg.endDir(), out: math.NaN()})
			if sg.kind == 'Z' && k == len(sub)-1 && len(sub) > 1 {
				// A closed subpath: its first and last vertices see the
				// first segment going out and the closing one coming in.
				vs[first].in = vs[len(vs)-1].in
				vs[len(vs)-1].out = vs[first].out
			}
		}
		fillDirections(vs[first:])
		i = j
	}
	return vs
}

// fillDirections gives directions to vertices next to zero-length
// segments, from the nearest segment that has one, and makes a missing
// in or out direction the same as the other.
func fillDirections(vs []vertex) {
	for i := range vs {
		if math.IsNaN(vs[i].in) && i > 0 {
			vs[i].in = vs[i-1].in
		}
	}
	for i := len(vs) - 1; i >= 0; i-- {
		if math.IsNaN(vs[i].out) && i < len(vs)-1 {
			vs[i].out = vs[i+1].out
		}
	}
	for i := range vs {
		switch {
		case math.IsNaN(vs[i].in) && math.IsNaN(vs[i].out):
			vs[i].in, vs[i].out = 0, 0
		case math.IsNaN(vs[i].in):
			vs[i].in = vs[i].out
		case math.IsNaN(vs[i].out):
			vs[i].out = vs[i].in
		}
	}
}

// bisect is the direction halfway between coming in along a and going out
// along b. For a path that turns back it is to the right of b, as in
// browsers.
func bisect(a, b float64) float64 {
	const eps = 1e-9
	switch d := b - a; {
	case d > math.Pi-eps:
		a += 2 * math.Pi
	case d < -math.Pi-eps:
		b += 2 * math.Pi
	}
	return (a + b) / 2
}

// marker instantiates a <marker> at a vertex into out.
func (c *conv) marker(m *Element, v vertex, isStart bool, strokeWidth float64, out *Group) {
	if c.active[m] {
		return
	}
	ms := c.docStyle(m)
	mw := c.length(m, "markerWidth", ms, axisX, 3)
	mh := c.length(m, "markerHeight", ms, axisY, 3)
	if mw <= 0 || mh <= 0 {
		return
	}
	c.spendRepeat(m)
	vb, hasVB := parseViewBox(m)
	if viewBoxDisables(m) {
		return
	}
	// The angle.
	angle := 0.0
	orient, _ := m.attr("orient")
	switch strings.TrimSpace(orient) {
	case "auto":
		angle = bisect(v.in, v.out)
	case "auto-start-reverse":
		angle = bisect(v.in, v.out)
		if isStart {
			angle += math.Pi
		}
	default:
		angle = parseAngle(orient)
	}
	scale := 1.0
	var at *gfx.Point
	if u, _ := m.attr("markerUnits"); strings.TrimSpace(u) != "userSpaceOnUse" {
		scale, at = strokeWidth, &v.pt
	}
	content := gfx.Identity
	if hasVB {
		content = viewBoxTransform(vb, parseAspect(m), mw, mh)
	}
	// Percentages in refX and refY, like markerWidth's, are of the
	// viewport the marker is used in (as browsers and resvg do).
	refX := c.length(m, "refX", ms, axisX, 0)
	refY := c.length(m, "refY", ms, axisY, 0)
	ref := content.Apply(gfx.Point{X: refX, Y: refY})

	g := &Group{
		Transform: gfx.Translate(-ref.X, -ref.Y).Then(gfx.Scale(scale, scale)).Then(gfx.Rotate(angle)).Then(gfx.Translate(v.pt.X, v.pt.Y)),
		Opacity:   1,
		markerAt:  at,
	}
	if ov := ident(ms, "overflow-x"); ov != "visible" && ov != "auto" {
		clip := gfx.Rect{W: mw, H: mh} // the marker's viewport
		g.ClipPath = &ClipPath{Transform: gfx.Identity, Root: &Group{Transform: gfx.Identity, Opacity: 1, Children: []Node{
			&Path{Data: gfx.NewPath().Rect(clip), Fill: &Fill{Paint: Color{gfx.RGB(0, 0, 0)}, Opacity: 1}},
		}}}
	}
	inner := &Group{Transform: content, Opacity: 1}
	c.active[m] = true
	vp := gfx.Rect{W: mw, H: mh}
	if hasVB {
		vp = vb
	}
	c.vp = append(c.vp, vp)
	c.children(m, ms, inner)
	c.vp = c.vp[:len(c.vp)-1]
	delete(c.active, m)
	if len(inner.Children) == 0 {
		return
	}
	g.Children = []Node{inner}
	out.Children = append(out.Children, g)
}

// parseAngle reads an <angle> or a number of degrees, in radians; 0 when
// it is invalid.
func parseAngle(v string) float64 {
	v = strings.TrimSpace(v)
	units := []struct {
		suffix string
		k      float64
	}{{"deg", math.Pi / 180}, {"grad", math.Pi / 200}, {"rad", 1}, {"turn", 2 * math.Pi}}
	for _, u := range units {
		if strings.HasSuffix(strings.ToLower(v), u.suffix) {
			f, err := strconv.ParseFloat(v[:len(v)-len(u.suffix)], 64)
			if err != nil {
				return 0
			}
			return f * u.k
		}
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0
	}
	return f * math.Pi / 180
}
