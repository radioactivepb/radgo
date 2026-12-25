package svg

import (
	"image/color"
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// docStyle returns an element's style in its document position. It is
// kept per element, so repeated calls do not walk the ancestors again.
func (c *conv) docStyle(e *Element) *cascade.Style {
	if e == nil {
		return c.st.page
	}
	if s, ok := c.docStyles[e]; ok {
		return s
	}
	s := c.st.style(e, c.docStyle(e.parent))
	if c.docStyles == nil {
		c.docStyles = map[*Element]*cascade.Style{}
	}
	c.docStyles[e] = s
	return s
}

// currentColor resolves the color property.
func (c *conv) currentColor(s *cascade.Style) gfx.Color {
	if s == nil {
		return gfx.RGB(0, 0, 0)
	}
	if col, ok := c.curColors[s]; ok {
		return col
	}
	col := c.resolveCurrentColor(s)
	if c.curColors == nil {
		c.curColors = map[*cascade.Style]gfx.Color{}
	}
	c.curColors[s] = col
	return col
}

func (c *conv) resolveCurrentColor(s *cascade.Style) gfx.Color {
	for ; s != nil; s = s.Parent() {
		v := css.TrimWhitespace(s.Value("color"))
		if len(v) != 1 {
			return gfx.RGB(0, 0, 0)
		}
		if v[0].Type == css.Ident && strings.EqualFold(v[0].Value, "currentcolor") {
			return c.currentColor(s.Parent())
		}
		cv, err := css.ParseColor(v[0])
		if err != nil {
			return gfx.RGB(0, 0, 0)
		}
		var cur css.Color
		if p := s.Parent(); p != nil {
			cur = toCSS(c.currentColor(p))
		}
		return toGfx(cv.Resolve(&css.ColorContext{CurrentColor: cur, Dark: c.dark(s)}))
	}
	return gfx.RGB(0, 0, 0)
}

// color resolves a <color> value.
func (c *conv) color(v css.Value, s *cascade.Style) (gfx.Color, bool) {
	if v.Type == css.Ident && strings.EqualFold(v.Value, "currentcolor") {
		return c.currentColor(s), true
	}
	cv, err := css.ParseColor(v)
	if err != nil {
		return gfx.Color{}, false
	}
	return toGfx(cv.Resolve(&css.ColorContext{CurrentColor: toCSS(c.currentColor(s)), Dark: c.dark(s)})), true
}

// dark reports whether system colors and light-dark() are the dark ones
// (CSS Color Adjustment 1, 2.2).
func (c *conv) dark(s *cascade.Style) bool {
	var light, dark bool
	for _, v := range s.Value("color-scheme") {
		if v.Type == css.Ident {
			light = light || strings.EqualFold(v.Value, "light")
			dark = dark || strings.EqualFold(v.Value, "dark")
		}
	}
	if light && dark {
		env := c.st.c.Env()
		return env != nil && strings.EqualFold(env.ColorScheme, "dark")
	}
	return dark
}

func toGfx(col css.Color) gfx.Color {
	n := color.NRGBAModel.Convert(col).(color.NRGBA)
	return gfx.Color{R: n.R, G: n.G, B: n.B, A: n.A}
}

func toCSS(g gfx.Color) css.Color {
	return css.RGB8(g.R, g.G, g.B, g.A)
}

// withOpacity multiplies a color's alpha.
func withOpacity(col gfx.Color, o float64) gfx.Color {
	col.A = uint8(math.Round(float64(col.A) * o))
	return col
}

// paint resolves fill and stroke for a path.
func (c *conv) paint(p *Path, e *Element, s *cascade.Style) {
	c.paintBox(p, e, s, p.Data.Bounds())
}

// paintBox is paint with the bounding box for objectBoundingBox paint
// servers given. e may be nil (text).
func (c *conv) paintBox(p *Path, e *Element, s *cascade.Style, bbox gfx.Rect) {
	if c.inClip {
		rule := gfx.NonZero
		if ident(s, "clip-rule") == "evenodd" {
			rule = gfx.EvenOdd
		}
		p.Fill = &Fill{Paint: Color{gfx.RGB(0, 0, 0)}, Opacity: 1, Rule: rule}
		return
	}
	if paint, ok := c.paintValue(s.Value("fill"), s, bbox); ok && paint != nil {
		rule := gfx.NonZero
		if ident(s, "fill-rule") == "evenodd" {
			rule = gfx.EvenOdd
		}
		p.Fill = &Fill{Paint: paint, Opacity: unitValue(s, "fill-opacity"), Rule: rule}
	}
	if paint, ok := c.paintValue(s.Value("stroke"), s, bbox); ok && paint != nil {
		st := c.strokeStyle(s)
		if e != nil {
			scalePathLength(&st, e, p.Data)
		}
		if st.Width > 0 {
			p.Stroke = &Stroke{Paint: paint, Opacity: unitValue(s, "stroke-opacity"), StrokeStyle: st}
			if ident(s, "vector-effect") == "non-scaling-stroke" {
				p.fixedStroke, c.fixedStrokes = true, true
				if e != nil {
					_, p.fixedDash = e.attr("pathLength")
				}
			}
			if len(st.Dash) > 0 && p.Data != nil {
				// A few bytes can ask for very many dashes.
				c.spendN(int(measure(p.Data).dashes(p.Stroke)) / 64)
			}
		}
	}
	p.Order = paintOrder(s)
	switch ident(s, "shape-rendering") {
	case "crispedges", "optimizespeed":
		p.Aliased = true
	}
}

// paintOrder resolves paint-order: the listed parts first, the others
// after them in their default order.
func paintOrder(s *cascade.Style) PaintOrder {
	var parts []PaintPart
	seen := [3]bool{}
	for _, v := range css.TrimWhitespace(s.Value("paint-order")) {
		if v.Type != css.Ident {
			continue
		}
		var p PaintPart
		switch strings.ToLower(v.Value) {
		case "fill":
			p = PartFill
		case "stroke":
			p = PartStroke
		case "markers":
			p = PartMarkers
		default:
			continue
		}
		if !seen[p] {
			seen[p] = true
			parts = append(parts, p)
		}
	}
	for p := PartFill; p <= PartMarkers; p++ {
		if !seen[p] {
			parts = append(parts, p)
		}
	}
	for i, o := range paintOrders {
		if o == [3]PaintPart(parts) {
			return PaintOrder(i)
		}
	}
	return FillStrokeMarkers
}

// scalePathLength scales dashes by the pathLength attribute: the
// author's length for the path, which dash lengths are measured in.
func scalePathLength(st *gfx.StrokeStyle, e *Element, data *gfx.Path) {
	v, ok := e.attr("pathLength")
	if !ok || len(st.Dash) == 0 {
		return
	}
	pl, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || pl < 0 || math.IsInf(pl, 0) || math.IsNaN(pl) {
		return
	}
	if pl == 0 {
		// An infinite scale: the first dash (or gap) covers the path.
		switch {
		case st.Dash[0] > 0:
			st.Dash = nil
		case st.Cap == gfx.ButtCap:
			st.Width = 0
		default: // the caps of the first dash
			st.Dash, st.DashOffset = []float64{0, 2 * (pathLength(data) + 1)}, 0
		}
		return
	}
	k := pathLength(data) / pl
	dash := make([]float64, len(st.Dash))
	for i, d := range st.Dash {
		dash[i] = d * k
	}
	st.Dash = dash
	st.DashOffset *= k
}

// pathLength measures a path, flattening curves.
func pathLength(p *gfx.Path) float64 {
	var total float64
	var cur, start gfx.Point
	dist := func(a, b gfx.Point) float64 { return math.Hypot(b.X-a.X, b.Y-a.Y) }
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo:
			cur, start = pts[0], pts[0]
		case gfx.PathLineTo:
			total += dist(cur, pts[0])
			cur = pts[0]
		case gfx.PathQuadTo, gfx.PathCubicTo:
			const n = 32
			prev := cur
			for i := 1; i <= n; i++ {
				t := float64(i) / n
				var q gfx.Point
				if op == gfx.PathQuadTo {
					u := 1 - t
					q = gfx.Point{X: u*u*cur.X + 2*u*t*pts[0].X + t*t*pts[1].X, Y: u*u*cur.Y + 2*u*t*pts[0].Y + t*t*pts[1].Y}
				} else {
					u := 1 - t
					q = gfx.Point{
						X: u*u*u*cur.X + 3*u*u*t*pts[0].X + 3*u*t*t*pts[1].X + t*t*t*pts[2].X,
						Y: u*u*u*cur.Y + 3*u*u*t*pts[0].Y + 3*u*t*t*pts[1].Y + t*t*t*pts[2].Y,
					}
				}
				total += dist(prev, q)
				prev = q
			}
			cur = pts[len(pts)-1]
		case gfx.PathClose:
			total += dist(cur, start)
			cur = start
		}
	})
	return total
}

// strokeStyle resolves the stroke geometry properties.
func (c *conv) strokeStyle(s *cascade.Style) gfx.StrokeStyle {
	st := gfx.StrokeStyle{Width: c.propLength(s, "stroke-width", axisOther, 1), MiterLimit: 4}
	switch ident(s, "stroke-linecap") {
	case "round":
		st.Cap = gfx.RoundCap
	case "square":
		st.Cap = gfx.SquareCap
	}
	switch ident(s, "stroke-linejoin") {
	case "round":
		st.Join = gfx.RoundJoin
	case "bevel":
		st.Join = gfx.BevelJoin
	}
	if v := css.TrimWhitespace(s.Value("stroke-miterlimit")); len(v) == 1 && v[0].Type == css.Number && v[0].Num >= 1 {
		st.MiterLimit = v[0].Num
	}
	var dash []float64
	sum := 0.0
	valid := true
	dashes := s.Value("stroke-dasharray")
	if !c.spendN(len(dashes) / repeatValues) {
		dashes = nil
	}
	for _, v := range dashes {
		switch v.Type {
		case css.Whitespace, css.Comma:
			continue
		case css.Ident:
			valid = false
		}
		f, ok := c.lengthOf(v, s, axisOther)
		if !ok || f < 0 {
			valid = false
			break
		}
		dash = append(dash, f)
		sum += f
	}
	if valid && sum > 0 {
		if len(dash)%2 == 1 {
			dash = append(dash, dash...)
		}
		st.Dash = dash
		st.DashOffset = c.propLength(s, "stroke-dashoffset", axisOther, 0)
	}
	return st
}

// paintValue resolves a <paint>: nil for none, ok false when invalid.
func (c *conv) paintValue(vs []css.Value, s *cascade.Style, bbox gfx.Rect) (Paint, bool) {
	vs = css.TrimWhitespace(vs)
	if len(vs) == 0 {
		return nil, false
	}
	v := vs[0]
	switch {
	case v.Type == css.Ident && strings.EqualFold(v.Value, "none"):
		return nil, true
	case v.Type == css.Ident && (strings.EqualFold(v.Value, "context-fill") || strings.EqualFold(v.Value, "context-stroke")):
		p := c.contextPaint(strings.EqualFold(v.Value, "context-stroke"), s)
		return p, true
	case v.Type == css.URL || v.IsFunction("url"):
		href := v.Value
		if v.Type == css.Function {
			args := css.TrimWhitespace(v.Children)
			if len(args) != 1 || args[0].Type != css.String {
				return nil, false
			}
			href = args[0].Value
		}
		var fallback []css.Value
		if len(vs) > 1 {
			fallback = css.TrimWhitespace(vs[1:])
		}
		ref := c.lookup(href)
		if ref != nil {
			if p, ok := c.server(ref, bbox); ok {
				return p, true
			}
			if len(fallback) == 0 {
				return nil, true
			}
		}
		if len(fallback) > 0 {
			return c.paintValue(fallback, s, bbox)
		}
		return nil, true
	}
	if col, ok := c.color(v, s); ok {
		return Color{col}, true
	}
	return nil, false
}

// maxHrefChain is the most elements of a paint server's href chain that
// are followed (the server included). Every paint server resolves its own
// chain, so without a bound n servers each linking to the next cost n*n
// (#388).
const maxHrefChain = 64

// hrefChain returns a paint server and the elements its href chain
// references, of the given names, stopping at cycles and after
// maxHrefChain elements.
func (c *conv) hrefChain(e *Element, names ...string) []*Element {
	chain := []*Element{e}
	seen := map[*Element]bool{e: true}
	for len(chain) < maxHrefChain {
		h, ok := e.href()
		if !ok {
			return chain
		}
		next := c.lookup(h)
		if next == nil || seen[next] || !next.is(names...) {
			return chain
		}
		seen[next] = true
		chain = append(chain, next)
		e = next
	}
	return chain
}

// chainAttr finds an attribute along an href chain.
func chainAttr(chain []*Element, name string) (string, *Element, bool) {
	for _, e := range chain {
		if v, ok := e.attr(name); ok {
			return v, e, true
		}
	}
	return "", nil, false
}

// chainTransform finds the transform of a paint server along its href
// chain: the CSS property, or the attribute of the given name. An empty or
// invalid attribute counts as not set, so the next element's applies (as in
// browsers). ok is false when the paint server cannot paint because the
// transform flattens it.
func (c *conv) chainTransform(chain []*Element, attr string, box gfx.Rect) (m gfx.Affine, ok bool) {
	for _, e := range chain {
		if v, _ := e.attr(attr); strings.TrimSpace(v) == "" && !hasDeclared(c.docStyle(e), "transform") {
			continue
		}
		if t, ok := c.namedTransform(e, c.docStyle(e), attr, box); ok {
			return t, t.A*t.D-t.B*t.C != 0
		}
	}
	return gfx.Identity, true
}

// hasDeclared reports whether a style rule or the style attribute, not a
// presentation attribute, sets a property.
func hasDeclared(s *cascade.Style, name string) bool {
	d := s.Declared(name)
	return d != nil && d.Source != cascade.FromHint
}

// server resolves a paint server for a shape with the given bounding
// box. ok is false when the server cannot paint it.
func (c *conv) server(e *Element, bbox gfx.Rect) (Paint, bool) {
	switch {
	case e.is("linearGradient", "radialGradient"):
		return c.gradient(e, bbox)
	case e.is("pattern"):
		// Patterns are shared like clip paths and masks.
		key := fxKey{e, bbox, c.viewport()}
		if r, ok := c.patternMemo[key]; ok {
			return r.p, r.ok
		}
		var p Paint
		var ok bool
		c.withoutContext(func() { p, ok = c.pattern(e, bbox) })
		if c.patternMemo == nil {
			c.patternMemo = map[fxKey]paintResult{}
		}
		c.patternMemo[key] = paintResult{p, ok}
		return p, ok
	}
	return nil, false
}

type paintResult struct {
	p  Paint
	ok bool
}

// unitsBBox reports whether a units attribute selects
// objectBoundingBox (its default is def).
func unitsBBox(v string, ok, def bool) bool {
	if !ok {
		return def
	}
	switch strings.TrimSpace(v) {
	case "userSpaceOnUse":
		return false
	case "objectBoundingBox":
		return true
	}
	return def
}

// gradBase is the part of a gradient that does not depend on the
// painted shape: its href chain and resolved stops.
type gradBase struct {
	chain []*Element
	stops []Stop
}

// gradientBase returns e's href chain and stops, resolved once per
// gradient element: every shape that uses the gradient shares them, so
// n shapes on a gradient of n stops cost n + n, not n*n (#388). The stops
// are memoized per element that holds them too, so n gradients that href
// one gradient of n stops share its stops as well.
func (c *conv) gradientBase(e *Element) ([]*Element, []Stop) {
	if b, ok := c.gradMemo[e]; ok {
		return b.chain, b.stops
	}
	b := gradBase{chain: c.hrefChain(e, "linearGradient", "radialGradient")}
	for _, g := range b.chain {
		if st := c.ownStops(g); len(st) > 0 {
			b.stops = st
			break
		}
	}
	if c.gradMemo == nil {
		c.gradMemo = map[*Element]gradBase{}
	}
	c.gradMemo[e] = b
	return b.chain, b.stops
}

// ownStops is stops(g), read once per gradient element.
func (c *conv) ownStops(g *Element) []Stop {
	if st, ok := c.stopMemo[g]; ok {
		return st
	}
	st := c.stops(g)
	if c.stopMemo == nil {
		c.stopMemo = map[*Element][]Stop{}
	}
	c.stopMemo[g] = st
	return st
}

// gradient resolves a linear or radial gradient.
func (c *conv) gradient(e *Element, bbox gfx.Rect) (Paint, bool) {
	chain, stops := c.gradientBase(e)
	if len(stops) == 0 {
		return nil, true
	}
	if len(stops) == 1 {
		return Color{stops[0].Color}, true
	}
	for _, g := range chain {
		c.spendRepeat(g)
	}
	uv, _, uok := chainAttr(chain, "gradientUnits")
	bboxUnits := unitsBBox(uv, uok, true)
	if bboxUnits && (bbox.W == 0 || bbox.H == 0) {
		return nil, false
	}
	ref := gfx.Rect{W: 1, H: 1}
	if !bboxUnits {
		vp := c.viewport()
		ref = gfx.Rect{W: vp.W, H: vp.H}
	}
	m, ok := c.chainTransform(chain, "gradientTransform", ref)
	if !ok {
		return nil, false
	}
	m = c.aroundOrigin(m, c.docStyle(e), ref, false)
	if bboxUnits {
		m = m.Then(gfx.Affine{A: bbox.W, D: bbox.H, E: bbox.X, F: bbox.Y})
	}
	spread := gfx.Pad
	if sv, _, ok := chainAttr(chain, "spreadMethod"); ok {
		switch strings.TrimSpace(sv) {
		case "reflect":
			spread = gfx.Reflect
		case "repeat":
			spread = gfx.Repeat
		}
	}
	s := c.docStyle(e)
	// Geometry attributes come only from gradients of the same kind
	// in the href chain.
	var same []*Element
	for _, g := range chain {
		if g.Name == e.Name {
			same = append(same, g)
		}
	}
	coord := func(name string, ax axis, def float64) float64 {
		v, _, ok := chainAttr(same, name)
		if !ok {
			return def
		}
		vs := css.TrimWhitespace(css.ParseComponentValues(v))
		if len(vs) != 1 {
			return def
		}
		if bboxUnits {
			switch vs[0].Type {
			case css.Number:
				return vs[0].Num
			case css.Percentage:
				return vs[0].Num / 100
			}
		}
		if f, ok := c.lengthOf(vs[0], s, ax); ok {
			return f
		}
		return def
	}
	if e.is("linearGradient") {
		full := 1.0
		if !bboxUnits {
			full = c.viewport().W
		}
		g := &LinearGradient{ID: e.ID(), Transform: m, Spread: spread, Stops: stops, LinearRGB: ident(s, "color-interpolation") == "linearrgb"}
		g.X1 = coord("x1", axisX, 0)
		g.Y1 = coord("y1", axisY, 0)
		g.X2 = coord("x2", axisX, full)
		g.Y2 = coord("y2", axisY, 0)
		if g.X1 == g.X2 && g.Y1 == g.Y2 {
			return Color{stops[len(stops)-1].Color}, true
		}
		return g, true
	}
	half := 0.5
	vp := c.viewport()
	if !bboxUnits {
		half = 0
	}
	g := &RadialGradient{ID: e.ID(), Transform: m, Spread: spread, Stops: stops, LinearRGB: ident(s, "color-interpolation") == "linearrgb"}
	g.CX = coord("cx", axisX, half+(1-boolF(bboxUnits))*vp.W/2)
	g.CY = coord("cy", axisY, half+(1-boolF(bboxUnits))*vp.H/2)
	g.R = coord("r", axisOther, half+(1-boolF(bboxUnits))*math.Sqrt((vp.W*vp.W+vp.H*vp.H)/2)/2)
	g.FX = coord("fx", axisX, g.CX)
	g.FY = coord("fy", axisY, g.CY)
	g.FR = math.Max(0, coord("fr", axisOther, 0))
	if g.R <= 0 {
		return Color{stops[len(stops)-1].Color}, true
	}
	if g.FR == g.R {
		// Browsers paint the first stop inside the focal circle and the
		// last outside, as if fr were just under r.
		g.FR = g.R * (1 - 1e-9)
	}
	return g, true
}

func boolF(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// stops reads a gradient's stop elements.
func (c *conv) stops(g *Element) []Stop {
	var out []Stop
	gs := c.docStyle(g)
	last := 0.0
	for ch := range g.kids() {
		if !ch.is("stop") {
			continue
		}
		s := c.st.style(ch, gs)
		off := 0.0
		if v, ok := ch.attr("offset"); ok {
			vs := css.TrimWhitespace(css.ParseComponentValues(v))
			if len(vs) == 1 {
				switch vs[0].Type {
				case css.Number:
					off = vs[0].Num
				case css.Percentage:
					off = vs[0].Num / 100
				}
			}
		}
		off = math.Max(0, math.Min(1, off))
		if off < last {
			off = last
		}
		last = off
		col := gfx.RGB(0, 0, 0)
		if v := css.TrimWhitespace(s.Value("stop-color")); len(v) == 1 {
			if cc, ok := c.color(v[0], s); ok {
				col = cc
			}
		}
		out = append(out, Stop{Offset: off, Color: withOpacity(col, unitValue(s, "stop-opacity"))})
	}
	return out
}

// pattern resolves a pattern paint server.
func (c *conv) pattern(e *Element, bbox gfx.Rect) (Paint, bool) {
	chain := c.hrefChain(e, "pattern")
	if c.active[e] {
		return nil, false
	}
	for _, p := range chain {
		c.spendRepeat(p)
	}
	uv, _, uok := chainAttr(chain, "patternUnits")
	bboxUnits := unitsBBox(uv, uok, true)
	cv, _, cok := chainAttr(chain, "patternContentUnits")
	contentBBox := unitsBBox(cv, cok, false)
	s := c.docStyle(e)
	coord := func(name string, ax axis) float64 {
		v, _, ok := chainAttr(chain, name)
		vs := css.TrimWhitespace(css.ParseComponentValues(v))
		if !ok || len(vs) != 1 {
			vs = []css.Value{{Token: css.Token{Type: css.Number}}}
		}
		if bboxUnits {
			f := 0.0
			switch vs[0].Type {
			case css.Number:
				f = vs[0].Num
			case css.Percentage:
				f = vs[0].Num / 100
			default:
				return 0
			}
			if ax == axisX {
				return bbox.X*boolF(name == "x") + f*bbox.W
			}
			return bbox.Y*boolF(name == "y") + f*bbox.H
		}
		f, _ := c.lengthOf(vs[0], s, ax)
		return f
	}
	if bboxUnits && (bbox.W == 0 || bbox.H == 0) {
		return nil, false
	}
	r := gfx.Rect{X: coord("x", axisX), Y: coord("y", axisY), W: coord("width", axisX), H: coord("height", axisY)}
	if r.W <= 0 || r.H <= 0 {
		return nil, false
	}
	vp := c.viewport()
	ref := gfx.Rect{W: vp.W, H: vp.H}
	if bboxUnits {
		ref = bbox
	}
	m, ok := c.chainTransform(chain, "patternTransform", ref)
	if !ok {
		return nil, false
	}
	m = c.aroundOrigin(m, s, ref, false)
	var content *Element
	for _, p := range chain {
		if p.children > 0 {
			content = p
			break
		}
	}
	root := &Group{Transform: gfx.Translate(r.X, r.Y), Opacity: 1}
	var vbOwner *Element
	for _, p := range chain {
		if viewBoxDisables(p) {
			return nil, true
		}
		if _, ok := parseViewBox(p); ok {
			vbOwner = p
			break
		}
	}
	vpSave := len(c.vp)
	if vbOwner != nil {
		vb, _ := parseViewBox(vbOwner)
		root.Transform = viewBoxTransform(vb, parseAspect(vbOwner), r.W, r.H).Then(gfx.Translate(r.X, r.Y))
		c.vp = append(c.vp, vb)
	} else if contentBBox {
		// Content in bounding box units is scaled by the box, with its
		// origin at the tile's corner.
		root.Transform = gfx.Scale(bbox.W, bbox.H).Then(gfx.Translate(r.X, r.Y))
	}
	if content != nil {
		c.active[e] = true
		cs := c.docStyle(content)
		c.children(content, cs, root)
		delete(c.active, e)
	}
	c.vp = c.vp[:vpSave]
	if len(root.Children) == 0 {
		return nil, true
	}
	return &Pattern{ID: e.ID(), Rect: r, Transform: m, Root: &Group{Transform: gfx.Identity, Opacity: 1, Children: []Node{root}}}, true
}
