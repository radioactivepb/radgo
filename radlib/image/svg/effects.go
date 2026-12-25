package svg

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/math/geom"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// clipMaskFilter records the clip-path, mask and filter references of
// an element; they are resolved by finish once the group's content,
// and so its bounding box, is known.
func (c *conv) clipMaskFilter(g *Group, e *Element, s *cascade.Style) {
	if c.inClip {
		g.Opacity, g.BlendMode, g.Isolate = 1, gfx.SrcOver, false
	}
	c.pending[g] = pendingFX{e: e, s: s, before: gfx.Identity}
}

// pendingFX is a group's unresolved effects.
type pendingFX struct {
	e *Element
	s *cascade.Style
	// before is what the group's transform has in front of the element's
	// own: the translation of a use.
	before gfx.Affine
}

func (p pendingFX) after(m gfx.Affine) pendingFX {
	p.before = m
	return p
}

// boxTransform transforms a group whose transform-box is one of its own
// boxes, which are only known now that its content is built.
func (c *conv) boxTransform(g *Group, p pendingFX) {
	name := ident(p.s, "transform-box")
	if name == "view-box" || name == "" || !p.e.is("g", "a", "svg", "switch", "use", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "image", "text") || p.e.parent == nil {
		return
	}
	box := c.boxFor(name, c.groupBounds(g), func() gfx.Rect { return c.groupStrokeBounds(g) })
	g.Transform = p.before.Then(c.transformIn(p.e, p.s, transformRect(box, p.before)))
}

// refURL extracts the IRI of a url() value, or "" for none; ok is
// false for anything else.
func refURL(vs []css.Value) (string, bool) {
	vs = css.TrimWhitespace(vs)
	if len(vs) == 0 {
		return "", true
	}
	v := vs[0]
	switch {
	case len(vs) == 1 && v.Type == css.Ident && strings.EqualFold(v.Value, "none"):
		return "", true
	case v.Type == css.URL:
		return v.Value, true
	case v.IsFunction("url"):
		args := css.TrimWhitespace(v.Children)
		if len(args) == 1 && args[0].Type == css.String {
			return args[0].Value, true
		}
	}
	return "", false
}

// finish resolves a group's clip path, mask and filters. Like browsers,
// it ignores references to missing elements, to elements of the wrong
// kind and to clip paths or masks that are being resolved (cycles). It
// reports false when the group must not render: a clip path, mask or
// filter in objectBoundingBox units on content with an empty bounding
// box, or a filter that cannot be used (see filters).
func (c *conv) finish(g *Group) bool {
	p, ok := c.pending[g]
	if !ok {
		return true
	}
	delete(c.pending, g)
	c.boxTransform(g, p)
	var bbox gfx.Rect
	clip := p.s.Value("clip-path")
	clipRef, clipOK := refURL(clip)
	maskRef, _ := refURL(p.s.Value("mask-image"))
	if clipRef != "" || !clipOK || maskRef != "" {
		bbox = c.groupBounds(g)
	}
	if !clipOK {
		if cp, ok := c.shapeClip(clip, p.s, g, bbox); ok {
			g.ClipPath = cp
		}
	} else if href := clipRef; href != "" {
		if ref := c.lookup(href); ref != nil && ref.is("clipPath") && !c.active[ref] {
			cp, ok := c.clipPath(ref, bbox)
			if !ok {
				return false
			}
			g.ClipPath = cp
		}
	}
	if c.inClip {
		return true
	}
	if href, ok := refURL(p.s.Value("mask-image")); ok && href != "" {
		if ref := c.lookup(href); ref != nil && ref.is("mask") && !c.active[ref] {
			m, ok := c.mask(ref, bbox)
			if !ok {
				return false
			}
			g.Mask = maskMode(m, p.s)
		}
	}
	return c.filters(p.e, g, p.s, func() (gfx.Rect, bool) {
		b := c.groupBounds(g)
		return b, b.W > 0 && b.H > 0
	})
}

// hasFilter reports whether a group's pending effects include a filter,
// which draws even when the group has no content (feFlood, feImage).
func (c *conv) hasFilter(g *Group) bool {
	p, ok := c.pending[g]
	if !ok || c.inClip {
		return false
	}
	vs := css.TrimWhitespace(p.s.Value("filter"))
	return len(vs) > 0 && !(len(vs) == 1 && vs[0].Type == css.Ident && strings.EqualFold(vs[0].Value, "none"))
}

// clipPath resolves a clipPath element for content with the given
// bounding box.
func (c *conv) clipPath(e *Element, bbox gfx.Rect) (*ClipPath, bool) {
	// Clip paths are shared between the groups that reference them with
	// the same bounding box and viewport, so that nested references do
	// not multiply the tree.
	key := fxKey{e, bbox, c.viewport()}
	if r, ok := c.clipMemo[key]; ok {
		// The clip path is shared, but its segments are clipped to
		// again for every group.
		c.spendN(r.cost)
		return r.cp, r.ok
	}
	var cp *ClipPath
	var ok bool
	c.withoutContext(func() { cp, ok = c.resolveClipPath(e, bbox) })
	if c.clipMemo == nil {
		c.clipMemo = map[fxKey]clipResult{}
	}
	cost := 0
	if ok && simpleClip(cp) {
		cost = segments(cp.Root.Children[0].(*Path).Data) / 64
	}
	c.clipMemo[key] = clipResult{cp, ok, cost}
	return cp, ok
}

// fxKey identifies a resolution of a clip path or mask.
type fxKey struct {
	e        *Element
	bbox, vp gfx.Rect
}

type clipResult struct {
	cp *ClipPath
	ok bool
	// cost is what using it again takes from the node budget.
	cost int
}

type maskResult struct {
	m  *Mask
	ok bool
}

func (c *conv) resolveClipPath(e *Element, bbox gfx.Rect) (*ClipPath, bool) {
	if c.active[e] {
		return nil, false
	}
	c.active[e] = true
	defer delete(c.active, e)
	c.spendRepeat(e)
	s := c.docStyle(e)
	cp := &ClipPath{ID: e.ID(), Transform: gfx.Identity, Root: &Group{Transform: gfx.Identity, Opacity: 1}}
	units, uok := e.attr("clipPathUnits")
	ref := gfx.Rect{W: c.viewport().W, H: c.viewport().H}
	if unitsBBox(units, uok, false) {
		ref = bbox
	}
	cp.Transform = c.transformIn(e, s, ref)
	if unitsBBox(units, uok, false) {
		if bbox.W == 0 || bbox.H == 0 {
			return nil, false
		}
		cp.Transform = gfx.Affine{A: bbox.W, D: bbox.H, E: bbox.X, F: bbox.Y}.Then(cp.Transform)
	}
	save := c.inClip
	c.inClip = true
	for ch := range e.kids() {
		if !ch.is("path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text", "use") {
			continue
		}
		if ch.is("use") {
			href, _ := ch.href()
			ref := c.lookup(href)
			if ref == nil || !ref.is("path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text") {
				continue
			}
		}
		c.element(ch, s, cp.Root)
	}
	c.inClip = save
	// The clipPath's own clip-path clips the clip path.
	if href, ok := refURL(s.Value("clip-path")); ok && href != "" {
		if ref := c.lookup(href); ref != nil && ref.is("clipPath") && !c.active[ref] {
			inner, ok := c.clipPath(ref, bbox)
			if !ok {
				return nil, false
			}
			cp.ClipPath = inner
		}
	}
	return cp, true
}

// maskMode applies mask-mode, which can overrule what the mask itself says.
func maskMode(m *Mask, s *cascade.Style) *Mask {
	modes := css.SplitCommas(s.Value("mask-mode"))
	if len(modes) == 0 {
		return m
	}
	v := css.TrimWhitespace(modes[0])
	if len(v) != 1 || strings.EqualFold(v[0].Value, "match-source") {
		return m
	}
	if alpha := strings.EqualFold(v[0].Value, "alpha"); alpha != m.Alpha {
		q := *m
		q.Alpha = alpha
		return &q
	}
	return m
}

// mask resolves a mask element for content with the given bounding
// box.
func (c *conv) mask(e *Element, bbox gfx.Rect) (*Mask, bool) {
	key := fxKey{e, bbox, c.viewport()}
	if r, ok := c.maskMemo[key]; ok {
		return r.m, r.ok
	}
	var m *Mask
	var ok bool
	c.withoutContext(func() { m, ok = c.resolveMask(e, bbox) })
	if c.maskMemo == nil {
		c.maskMemo = map[fxKey]maskResult{}
	}
	c.maskMemo[key] = maskResult{m, ok}
	return m, ok
}

func (c *conv) resolveMask(e *Element, bbox gfx.Rect) (*Mask, bool) {
	if c.active[e] {
		return nil, false
	}
	c.active[e] = true
	defer delete(c.active, e)
	c.spendRepeat(e)
	s := c.docStyle(e)
	units, uok := e.attr("maskUnits")
	bboxUnits := unitsBBox(units, uok, true)
	cunits, cok := e.attr("maskContentUnits")
	contentBBox := unitsBBox(cunits, cok, false)
	if (bboxUnits || contentBBox) && (bbox.W == 0 || bbox.H == 0) {
		return nil, false
	}
	coord := func(name string, ax axis, def float64) float64 {
		v, ok := e.attr(name)
		f := def
		if ok {
			vs := css.TrimWhitespace(css.ParseComponentValues(v))
			if len(vs) == 1 {
				if bboxUnits {
					switch vs[0].Type {
					case css.Number:
						f = vs[0].Num
					case css.Percentage:
						f = vs[0].Num / 100
					}
				} else if l, ok := c.lengthOf(vs[0], s, ax); ok {
					f = l
				}
			}
		}
		if !bboxUnits {
			return f
		}
		switch name {
		case "x":
			return bbox.X + f*bbox.W
		case "y":
			return bbox.Y + f*bbox.H
		case "width":
			return f * bbox.W
		}
		return f * bbox.H
	}
	var r gfx.Rect
	if bboxUnits {
		r = gfx.Rect{X: coord("x", axisX, -0.1), Y: coord("y", axisY, -0.1), W: coord("width", axisX, 1.2), H: coord("height", axisY, 1.2)}
	} else {
		vp := c.viewport()
		r = gfx.Rect{X: coord("x", axisX, -0.1*vp.W), Y: coord("y", axisY, -0.1*vp.H), W: coord("width", axisX, 1.2*vp.W), H: coord("height", axisY, 1.2*vp.H)}
	}
	if r.W <= 0 || r.H <= 0 {
		return nil, false
	}
	m := &Mask{ID: e.ID(), Rect: r, Alpha: ident(s, "mask-type") == "alpha", LinearRGB: ident(s, "color-interpolation") == "linearrgb", Root: &Group{Transform: gfx.Identity, Opacity: 1}}
	if contentBBox {
		m.Root.Transform = gfx.Affine{A: bbox.W, D: bbox.H, E: bbox.X, F: bbox.Y}
	}
	c.children(e, s, m.Root)
	if href, ok := refURL(s.Value("mask-image")); ok && href != "" {
		if ref := c.lookup(href); ref != nil && ref.is("mask") && !c.active[ref] {
			if inner, ok := c.mask(ref, bbox); ok {
				m.Mask = maskMode(inner, s)
			}
		}
	}
	return m, true
}

// groupBounds is the bounding box of a group's content in its own
// coordinates (before its Transform), without strokes.
func groupBounds(g *Group) gfx.Rect { return (*conv)(nil).groupBounds(g) }

// groupBounds is groupBounds remembering the bounds of finished groups,
// so that nested groups are not walked again for every ancestor.
func (c *conv) groupBounds(g *Group) gfx.Rect {
	if g == nil {
		return gfx.Rect{}
	}
	if c != nil {
		if b, ok := c.bounds[g]; ok {
			return b
		}
	}
	var r gfx.Rect
	first := true
	add := func(b gfx.Rect) {
		if first {
			r, first = b, false
			return
		}
		x0, y0 := math.Min(r.X, b.X), math.Min(r.Y, b.Y)
		x1, y1 := math.Max(r.X+r.W, b.X+b.W), math.Max(r.Y+r.H, b.Y+b.H)
		r = gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	for _, n := range g.Children {
		switch n := n.(type) {
		case *Path:
			add(tightBounds(n.Data))
		case *Group:
			b := c.groupBounds(n)
			if b.W == 0 && b.H == 0 && b.X == 0 && b.Y == 0 && len(n.Children) == 0 {
				continue
			}
			add(transformRect(b, n.Transform))
		case *Glyph:
			if b, ok := n.bounds(); ok {
				add(b)
			}
		case *Image:
			add(n.Box)
		}
	}
	if c != nil {
		if c.bounds == nil {
			c.bounds = map[*Group]gfx.Rect{}
		}
		c.bounds[g] = r
	}
	return r
}

// visualBounds is the box a group's rendering stays inside, in its own
// coordinates: strokes and markers count, and nested groups' filters. ok
// is false when it draws nothing. Clip paths and masks do not make it
// smaller.
func (c *conv) visualBounds(g *Group) (r gfx.Rect, ok bool) {
	if b, ok := c.visual[g]; ok {
		return b.r, b.ok
	}
	add := func(b gfx.Rect) {
		if math.IsNaN(b.X + b.Y + b.W + b.H) {
			return
		}
		if !ok {
			r, ok = b, true
			return
		}
		r = unionRect(r, b)
	}
	var group func(g *Group)
	group = func(n *Group) {
		b, drawn := c.visualBounds(n)
		if len(n.Filters) > 0 {
			// Filters may draw all over their regions.
			b, drawn = n.Filters[len(n.Filters)-1].Rect, true
		}
		if drawn {
			add(transformRect(b, n.Transform))
		}
	}
	for _, n := range g.Children {
		switch n := n.(type) {
		case *Path:
			if n.Data != nil && !n.Data.Empty() {
				b := tightBounds(n.Data)
				if n.Fill != nil {
					add(b)
				}
				if n.Stroke != nil {
					add(growRect(b, strokeReach(n.Stroke)))
				}
			}
			if n.Markers != nil {
				group(n.Markers)
			}
		case *Group:
			group(n)
		case *Glyph:
			if b, ok := n.bounds(); ok {
				add(b)
			}
		case *Image:
			b := n.View
			if !n.Clip.Empty() {
				b = b.Intersect(n.Clip)
			}
			add(b)
		}
	}
	if c.visual == nil {
		c.visual = map[*Group]visualBox{}
	}
	c.visual[g] = visualBox{r, ok}
	return r, ok
}

// visualBox is a result of visualBounds.
type visualBox struct {
	r  gfx.Rect
	ok bool
}

// strokeReach is how far a stroke can reach from its path.
func strokeReach(s *Stroke) float64 {
	w := s.Width
	if w == 0 {
		w = 1
	}
	k := 1.0
	if s.Cap == gfx.SquareCap {
		k = math.Sqrt2
	}
	if s.Join == gfx.MiterJoin {
		m := s.MiterLimit
		if m == 0 {
			m = 10
		}
		k = math.Max(k, m)
	}
	return math.Abs(w) / 2 * k
}

// growRect moves every side of r out by d.
func growRect(r gfx.Rect, d float64) gfx.Rect {
	return gfx.Rect{X: r.X - d, Y: r.Y - d, W: r.W + 2*d, H: r.H + 2*d}
}

// unionRect is the smallest rectangle around a and b, which may be thin.
func unionRect(a, b gfx.Rect) gfx.Rect {
	x0, y0 := math.Min(a.X, b.X), math.Min(a.Y, b.Y)
	x1, y1 := math.Max(a.X+a.W, b.X+b.W), math.Max(a.Y+a.H, b.Y+b.H)
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// transformRect is the bounding box of a transformed rectangle.
func transformRect(r gfx.Rect, m gfx.Affine) gfx.Rect {
	pts := [4]gfx.Point{{X: r.X, Y: r.Y}, {X: r.X + r.W, Y: r.Y}, {X: r.X, Y: r.Y + r.H}, {X: r.X + r.W, Y: r.Y + r.H}}
	x0, y0 := math.Inf(1), math.Inf(1)
	x1, y1 := math.Inf(-1), math.Inf(-1)
	for _, p := range pts {
		q := m.Apply(p)
		x0, y0 = math.Min(x0, q.X), math.Min(y0, q.Y)
		x1, y1 = math.Max(x1, q.X), math.Max(y1, q.Y)
	}
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// tightBounds is the bounding box of a path's outline, with curves
// measured at their extremes rather than their control points, as the
// SVG object bounding box is defined.
func tightBounds(p *gfx.Path) gfx.Rect {
	if p == nil {
		return gfx.Rect{}
	}
	r := geom.EmptyRect
	var cur geom.Point
	pt := func(q gfx.Point) geom.Point { return geom.Point{X: q.X, Y: q.Y} }
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo, gfx.PathLineTo:
			cur = pt(pts[0])
			r = r.Union(geom.BoundsOf(cur, cur))
		case gfx.PathQuadTo:
			b := geom.QuadBez{P0: cur, P1: pt(pts[0]), P2: pt(pts[1])}
			r = r.Union(b.Bounds())
			cur = pt(pts[1])
		case gfx.PathCubicTo:
			b := geom.CubicBez{P0: cur, P1: pt(pts[0]), P2: pt(pts[1]), P3: pt(pts[2])}
			r = r.Union(b.Bounds())
			cur = pt(pts[2])
		}
	})
	if r.Min.X > r.Max.X {
		return gfx.Rect{}
	}
	return gfx.Rect{X: r.Min.X, Y: r.Min.Y, W: r.Max.X - r.Min.X, H: r.Max.Y - r.Min.Y}
}
