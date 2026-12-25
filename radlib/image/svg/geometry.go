package svg

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// geometry lists the attributes that are CSS properties too (SVG 2,
// "Geometry Properties"), and the elements they are properties of.
var geometry = map[string][]string{
	"x":      {"svg", "rect", "image", "foreignObject", "use"},
	"y":      {"svg", "rect", "image", "foreignObject", "use"},
	"width":  {"rect", "image", "foreignObject"}, // and the outermost svg
	"height": {"rect", "image", "foreignObject"},
	"cx":     {"circle", "ellipse"},
	"cy":     {"circle", "ellipse"},
	"r":      {"circle"},
	"rx":     {"ellipse", "rect"},
	"ry":     {"ellipse", "rect"},
}

// geometryHint reports whether a geometry attribute has to go through the
// cascade: when it holds var() or another function. Plain numbers, which
// are nearly all there are, are read from the attribute.
func geometryHint(e *Element, name, value string) bool {
	return strings.IndexByte(value, '(') >= 0 && isGeometry(e, name)
}

// isGeometry reports whether name is a geometry property of e.
func isGeometry(e *Element, name string) bool {
	return e.is(geometry[name]...) || e.parent == nil && e.is("svg") && (name == "width" || name == "height")
}

// geomValue is a geometry property of an element: what a style rule or the
// style attribute sets, else the attribute. ok is false when it is not set,
// invalid, or auto.
func (c *conv) geomValue(e *Element, s *cascade.Style, name string) (v css.Value, ok bool) {
	var vs []css.Value
	if s.Declared(name) != nil && isGeometry(e, name) {
		vs = s.Value(name)
	} else if a, ok := e.attr(name); ok {
		vs = css.ParseComponentValues(a)
	}
	vs = css.TrimWhitespace(vs)
	if len(vs) != 1 || vs[0].Type == css.Ident {
		return css.Value{}, false
	}
	return vs[0], true
}

// geomLength is a geometry property as a length; ok is false when it is
// not set, invalid, or auto.
func (c *conv) geomLength(e *Element, s *cascade.Style, name string, ax axis) (float64, bool) {
	v, ok := c.geomValue(e, s, name)
	if !ok {
		return 0, false
	}
	return c.lengthOf(v, s, ax)
}

// geom is geomLength with a default.
func (c *conv) geom(e *Element, s *cascade.Style, name string, ax axis, def float64) float64 {
	if f, ok := c.geomLength(e, s, name, ax); ok {
		return f
	}
	return def
}

// radii reads rx and ry: one that is not set, or negative, is as big as the
// other.
func (c *conv) radii(e *Element, s *cascade.Style) (rx, ry float64) {
	rx, okx := c.geomLength(e, s, "rx", axisX)
	ry, oky := c.geomLength(e, s, "ry", axisY)
	okx, oky = okx && rx >= 0, oky && ry >= 0
	switch {
	case okx && oky:
		return rx, ry
	case okx:
		return rx, rx
	case oky:
		return ry, ry
	}
	return 0, 0
}

// pathData is the path data of a path element: the d property, which a
// style rule may set, or the d attribute.
func (c *conv) pathData(e *Element, s *cascade.Style) string {
	if d := s.Declared("d"); d != nil {
		if v := css.TrimWhitespace(s.Value("d")); len(v) == 1 && v[0].IsFunction("path") {
			_, data := pathFunction(v[0])
			c.spendN(len(data) / repeatBytes)
			return data
		}
		return ""
	}
	d, _ := e.attr("d")
	return d
}

// pathFunction reads path([<fill-rule>,]? <string>).
func pathFunction(v css.Value) (gfx.FillRule, string) {
	rule, data := gfx.NonZero, ""
	for _, a := range v.Children {
		switch {
		case a.Type == css.Ident && strings.EqualFold(a.Value, "evenodd"):
			rule = gfx.EvenOdd
		case a.Type == css.String:
			data = a.Value
		}
	}
	return rule, data
}

// unitLength converts a length to px. vw, vh and the like are of the
// picture's size.
func (c *conv) unitLength(n float64, unit string, fontSize float64) (float64, bool) {
	switch u := strings.ToLower(unit); u {
	case "ch", "ex":
		if f := c.unitFace; f != nil {
			m := c.faceMetrics(f)
			per := m.xHeight
			if u == "ch" {
				per = float64(f.AdvanceWidth(f.GlyphIndex('0')))
			}
			if per > 0 && m.upem > 0 {
				return n * per / m.upem * fontSize, true
			}
		}
	case "rem":
		return n * c.rootFontSize, true
	case "vw", "svw", "lvw", "dvw", "vi", "svi", "lvi", "dvi":
		return n / 100 * c.size.W, true
	case "vh", "svh", "lvh", "dvh", "vb", "svb", "lvb", "dvb":
		return n / 100 * c.size.H, true
	case "vmin", "svmin", "lvmin", "dvmin":
		return n / 100 * math.Min(c.size.W, c.size.H), true
	case "vmax", "svmax", "lvmax", "dvmax":
		return n / 100 * math.Max(c.size.W, c.size.H), true
	}
	return absLength(n, unit, fontSize)
}

// lengthIn resolves one length token, with percentages of full.
func (c *conv) lengthIn(v css.Value, s *cascade.Style, full float64) (float64, bool) {
	fontSize := func() float64 {
		if s == nil {
			return 16
		}
		return numPx(s.Value("font-size"), 16)
	}
	switch v.Type {
	case css.Number:
		return v.Num, true
	case css.Percentage:
		return v.Num / 100 * full, true
	case css.Dimension:
		return c.unitLength(v.Num, v.Unit, fontSize())
	case css.Function:
		m, err := css.ParseMath(v)
		if err != nil {
			return 0, false
		}
		fs := fontSize()
		q, err := m.Eval(&css.MathEnv{
			Percent: &css.Quantity{Value: full, Unit: "px"},
			Length:  func(n float64, unit string) (float64, bool) { return c.unitLength(n, unit, fs) },
		})
		if err == nil && (q.Unit == "px" || q.Unit == "") {
			return q.Value, true
		}
	}
	return 0, false
}

// boxFor is the box that a property's percentages and keywords are of for
// an element with the given bounding box: transform-box, or the geometry
// box of a clip-path. stroke gives the box with the stroke.
func (c *conv) boxFor(name string, bbox gfx.Rect, stroke func() gfx.Rect) gfx.Rect {
	switch name {
	case "fill-box", "content-box", "padding-box":
		return bbox
	case "stroke-box", "border-box", "margin-box":
		return stroke()
	}
	vp := c.viewport()
	return gfx.Rect{W: vp.W, H: vp.H}
}

// groupStrokeBounds is groupBounds with the strokes.
func (c *conv) groupStrokeBounds(g *Group) gfx.Rect {
	if b, ok := c.strokeBoxes[g]; ok {
		return b
	}
	var r gfx.Rect
	first := true
	add := func(b gfx.Rect) {
		if first {
			r, first = b, false
			return
		}
		r = unionRect(r, b)
	}
	for _, n := range g.Children {
		switch n := n.(type) {
		case *Path:
			b := tightBounds(n.Data)
			if n.Stroke != nil {
				b = strokeBounds(n.Data, n.Stroke.StrokeStyle)
			}
			add(b)
		case *Group:
			if len(n.Children) > 0 {
				add(transformRect(c.groupStrokeBounds(n), n.Transform))
			}
		case *Glyph:
			if b, ok := n.bounds(); ok {
				add(b)
			}
		case *Image:
			add(n.Box)
		}
	}
	if c.strokeBoxes == nil {
		c.strokeBoxes = map[*Group]gfx.Rect{}
	}
	c.strokeBoxes[g] = r
	return r
}

// strokeBounds is the bounding box of a path with its stroke, as if the
// stroke had no dashes.
func strokeBounds(p *gfx.Path, st gfx.StrokeStyle) gfx.Rect {
	hw := st.Width / 2
	r := tightBounds(p)
	if hw <= 0 {
		return r
	}
	x0, y0, x1, y1 := r.X, r.Y, r.X+r.W, r.Y+r.H
	add := func(x, y float64) {
		x0, y0 = math.Min(x0, x), math.Min(y0, y)
		x1, y1 = math.Max(x1, x), math.Max(y1, y)
	}
	// side adds both sides of the stroke at a point with a direction.
	side := func(q gfx.Point, a float64) {
		sin, cos := math.Sincos(a)
		add(q.X-hw*sin, q.Y+hw*cos)
		add(q.X+hw*sin, q.Y-hw*cos)
	}
	round := func(q gfx.Point) {
		add(q.X-hw, q.Y-hw)
		add(q.X+hw, q.Y+hw)
	}
	cap := func(q gfx.Point, a float64) { // a points out of the path
		side(q, a)
		switch st.Cap {
		case gfx.RoundCap:
			round(q)
		case gfx.SquareCap:
			sin, cos := math.Sincos(a)
			side(gfx.Point{X: q.X + hw*cos, Y: q.Y + hw*sin}, a)
		}
	}
	join := func(q gfx.Point, in, out float64) {
		switch st.Join {
		case gfx.RoundJoin:
			round(q)
		case gfx.MiterJoin:
			turn := math.Remainder(out-in, 2*math.Pi)
			if k := math.Cos(turn / 2); k > 1e-9 && 1/k <= st.MiterLimit {
				// The tip is on the outer side, on the line that halves
				// the corner.
				a := in + turn/2 - math.Copysign(math.Pi/2, turn)
				sin, cos := math.Sincos(a)
				add(q.X+hw/k*cos, q.Y+hw/k*sin)
			}
		}
	}
	var cur, start gfx.Point
	var first, last float64
	drawn := false
	line := func(q gfx.Point) {
		if q == cur {
			return
		}
		a := math.Atan2(q.Y-cur.Y, q.X-cur.X)
		side(cur, a)
		side(q, a)
		if drawn {
			join(cur, last, a)
		} else {
			first, drawn = a, true
		}
		cur, last = q, a
	}
	curve := func(at func(t float64) gfx.Point, end gfx.Point) {
		const n = 48
		for i := 1; i < n; i++ {
			line(at(float64(i) / n))
		}
		line(end)
	}
	finish := func() {
		if drawn {
			cap(start, first+math.Pi)
			cap(cur, last)
		}
		drawn = false
	}
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo:
			finish()
			cur, start = pts[0], pts[0]
		case gfx.PathLineTo:
			line(pts[0])
		case gfx.PathQuadTo:
			p0, p1, p2 := cur, pts[0], pts[1]
			curve(func(t float64) gfx.Point {
				u := 1 - t
				return gfx.Point{X: u*u*p0.X + 2*u*t*p1.X + t*t*p2.X, Y: u*u*p0.Y + 2*u*t*p1.Y + t*t*p2.Y}
			}, p2)
		case gfx.PathCubicTo:
			p0, p1, p2, p3 := cur, pts[0], pts[1], pts[2]
			curve(func(t float64) gfx.Point {
				u := 1 - t
				a, b, c, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
				return gfx.Point{X: a*p0.X + b*p1.X + c*p2.X + d*p3.X, Y: a*p0.Y + b*p1.Y + c*p2.Y + d*p3.Y}
			}, p3)
		case gfx.PathClose:
			line(start)
			if drawn {
				join(start, last, first)
			}
			cur, drawn = start, false
		}
	})
	finish()
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}
