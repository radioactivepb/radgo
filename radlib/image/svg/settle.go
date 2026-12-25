package svg

import (
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// This file has what is only known once a part of the tree is built: the
// paints of context-fill and context-stroke, and how big the strokes of
// vector-effect: non-scaling-stroke are.

// A paintContext is the element that context-fill and context-stroke take
// their paints from: the shape that a marker is drawn on, or a use.
type paintContext struct {
	path *Path
	s    *cascade.Style
	used bool // some paint in the content refers to it
}

// A contextPaint stands for the fill or the stroke of a context until its
// content is built. There is none left in a finished tree.
type contextPaint struct {
	from   *paintContext
	stroke bool
	// color is the color property where it is used: what the context's
	// paint means there when it is currentcolor.
	color gfx.Color
}

func (*contextPaint) isPaint() {}

// contextPaint returns the paint for context-fill or context-stroke, nil
// where there is no context.
func (c *conv) contextPaint(stroke bool, s *cascade.Style) Paint {
	if c.context == nil {
		return nil
	}
	c.context.used = true
	return &contextPaint{from: c.context, stroke: stroke, color: c.currentColor(s)}
}

// withoutContext runs fn for content that has no context element: that of
// masks, patterns and clip paths, which are shared.
func (c *conv) withoutContext(fn func()) {
	save := c.context
	c.context = nil
	fn()
	c.context = save
}

// inContext builds content for a context element. Its path may be given
// its paints by finish, which runs in the context outside.
func (c *conv) inContext(ctx *paintContext, build func() *Group, finish func(*Group)) {
	save := c.context
	c.context = ctx
	g := build()
	c.context = save
	if !ctx.used {
		return
	}
	if finish != nil {
		finish(g)
	}
	c.setContext(g, g.Transform, ctx)
}

// setContext puts the paints of a context in for those that refer to it in
// a group. m maps the group's coordinates to those of the context.
func (c *conv) setContext(g *Group, m gfx.Affine, ctx *paintContext) {
	c.spendN(len(g.Children) / 8)
	paint := func(p Paint) Paint {
		cp, ok := p.(*contextPaint)
		if !ok || cp.from != ctx {
			return p
		}
		name := "fill"
		p = nil
		if cp.stroke {
			name = "stroke"
			if ctx.path.Stroke != nil {
				p = ctx.path.Stroke.Paint
			}
		} else if ctx.path.Fill != nil {
			p = ctx.path.Fill.Paint
		}
		if p != nil && ident(ctx.s, name) == "currentcolor" {
			return Color{cp.color}
		}
		inv, ok := m.Invert()
		if !ok {
			return nil
		}
		return transformPaint(p, inv)
	}
	for _, n := range g.Children {
		switch n := n.(type) {
		case *Group:
			c.setContext(n, n.Transform.Then(m), ctx)
		case *Path:
			if n.Fill != nil {
				if n.Fill.Paint = paint(n.Fill.Paint); n.Fill.Paint == nil {
					n.Fill = nil
				}
			}
			if n.Stroke != nil {
				if n.Stroke.Paint = paint(n.Stroke.Paint); n.Stroke.Paint == nil {
					n.Stroke = nil
				}
			}
			if n.Markers != nil {
				c.setContext(n.Markers, n.Markers.Transform.Then(m), ctx)
			}
		}
	}
}

// transformPaint returns a paint for coordinates that m maps the paint's
// to.
func transformPaint(p Paint, m gfx.Affine) Paint {
	if m == gfx.Identity {
		return p
	}
	switch p := p.(type) {
	case *LinearGradient:
		q := *p
		q.Transform = q.Transform.Then(m)
		return &q
	case *RadialGradient:
		q := *p
		q.Transform = q.Transform.Then(m)
		return &q
	case *Pattern:
		q := *p
		q.Transform = q.Transform.Then(m)
		return &q
	}
	return p
}

// A settler gives the strokes that don't scale their size: a path with one
// is drawn in the coordinates of the document, in a group that undoes the
// transforms around it.
type settler struct {
	seen  map[*Group]bool // roots of masks and patterns, which are shared
	boxes conv            // what finished groups draw on
}

// group settles a group's content. m maps its coordinates to the
// document's. It reports whether that changed what the group draws on.
func (st *settler) group(g *Group, m gfx.Affine) (changed bool) {
	if g.Mask != nil {
		for mk := g.Mask; mk != nil; mk = mk.Mask {
			st.shared(mk.Root, m)
		}
	}
	for i, n := range g.Children {
		switch n := n.(type) {
		case *Group:
			changed = st.group(n, n.Transform.Then(m)) || changed
		case *Path:
			if n.Fill != nil {
				st.paint(n.Fill.Paint, m)
			}
			if n.Stroke != nil {
				st.paint(n.Stroke.Paint, m)
			}
			scales := !n.fixedStroke || m.A == 1 && m.B == 0 && m.C == 0 && m.D == 1
			if n.Markers != nil {
				if !scales {
					st.markers(n.Markers, m)
					changed = true
				}
				changed = st.group(n.Markers, n.Markers.Transform.Then(m)) || changed
			}
			if !scales && n.Stroke != nil {
				g.Children[i] = fixStroke(n, m)
				changed = true
			}
		}
	}
	if !changed || len(g.Filters) == 0 {
		return changed
	}
	// The boxes of filter functions were made for the sizes before.
	box, ok := st.boxes.visualBounds(g)
	for _, f := range g.Filters {
		if f.grow != nil && ok {
			f.moveTo(box)
		}
		box = f.Rect
	}
	return true
}

func (st *settler) shared(g *Group, m gfx.Affine) {
	if g == nil || st.seen[g] {
		return
	}
	if st.seen == nil {
		st.seen = map[*Group]bool{}
	}
	st.seen[g] = true
	st.group(g, g.Transform.Then(m))
}

func (st *settler) paint(p Paint, m gfx.Affine) {
	if pt, ok := p.(*Pattern); ok {
		st.shared(pt.Root, pt.Transform.Then(m))
	}
}

// markers scales the markers whose size is in stroke widths.
func (st *settler) markers(g *Group, m gfx.Affine) {
	k := math.Sqrt(math.Abs(m.A*m.D - m.B*m.C))
	if k == 0 {
		return
	}
	for _, n := range g.Children {
		if mg, ok := n.(*Group); ok && mg.markerAt != nil {
			at := *mg.markerAt
			mg.Transform = mg.Transform.Then(gfx.Translate(-at.X, -at.Y)).Then(gfx.Scale(1/k, 1/k)).Then(gfx.Translate(at.X, at.Y))
		}
	}
}

// fixStroke draws a path in the coordinates of the document.
func fixStroke(p *Path, m gfx.Affine) Node {
	inv, ok := m.Invert()
	if !ok {
		return p // flat: nothing to see
	}
	q := *p
	q.Data = p.Data.Clone().Transform(m)
	if p.Fill != nil {
		f := *p.Fill
		f.Paint = transformPaint(f.Paint, m)
		q.Fill = &f
	}
	if p.Stroke != nil {
		s := *p.Stroke
		s.Paint = transformPaint(s.Paint, m)
		if p.fixedDash && len(s.Dash) > 0 {
			// The dashes are in parts of the path's length.
			if l := pathLength(p.Data); l > 0 {
				k := pathLength(q.Data) / l
				s.Dash = append([]float64(nil), s.Dash...)
				for i := range s.Dash {
					s.Dash[i] *= k
				}
				s.DashOffset *= k
			}
		}
		q.Stroke = &s
	}
	if p.Markers != nil {
		q.Markers = &Group{Transform: m, Opacity: 1, Children: []Node{p.Markers}}
	}
	return &Group{Transform: inv, Opacity: 1, Children: []Node{&q}}
}
