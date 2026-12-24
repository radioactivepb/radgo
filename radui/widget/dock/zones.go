package dock

import (
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// dragItems is the Items of a Drag that moves panels: the Dock they
// belong to, the panels in tab order, and the one to select. Its type
// is unexported, so no other DragTarget takes it.
type dragItems struct {
	d   *Dock
	ids []string
	sel string
}

// newDrag returns a Drag of panels ids of d.
func (d *Dock) newDrag(ids []string, sel string) *widget.Drag {
	label := ""
	if p := d.panels[sel]; p != nil {
		label = p.Title
	}
	it := &dragItems{d: d, ids: ids, sel: sel}
	dr := &widget.Drag{Source: d, Items: it, Count: len(ids), Label: label}
	dr.OnEnd = func(window.DragAction) {
		d.ind.set(gfx.Rect{})
		d.dragEnded(dr, it)
	}
	return dr
}

// edgeZone is how near the dock's edge, in logical pixels, a drop
// makes a group along that whole edge.
const edgeZone = 16

// zone is where a drop at a point goes, and the rectangle (in the
// dock's coordinates) the indicator shows.
type zone struct {
	t    target
	rect gfx.Rect
}

// zoneAt returns where panels ids dropped at pos (the dock's
// coordinates) go; ok is false where they cannot go.
func (d *Dock) zoneAt(pos gfx.Point, ids []string) (z zone, ok bool) {
	b := d.Bounds()
	rtl := d.Direction() == widget.DirRTL
	physical := func(left bool) Side { // Start is the left in a left-to-right layout
		if left != rtl {
			return Start
		}
		return End
	}
	strip := func(r gfx.Rect, s Side) gfx.Rect {
		w := min(float64(DefaultSize), r.W/3)
		h := min(float64(DefaultSize), r.H/3)
		left := (s == Start) != rtl
		switch {
		case s == Top:
			return gfx.Rect{X: r.X, Y: r.Y, W: r.W, H: h}
		case s == Bottom:
			return gfx.Rect{X: r.X, Y: r.Y + r.H - h, W: r.W, H: h}
		case left:
			return gfx.Rect{X: r.X, Y: r.Y, W: w, H: r.H}
		}
		return gfx.Rect{X: r.X + r.W - w, Y: r.Y, W: w, H: r.H}
	}
	// A group, or the center.
	var hit *node
	var r gfx.Rect
	walk(d.m.root, func(n *node) bool {
		if !n.leaf() {
			return true
		}
		var w widget.Widget
		if n.center && len(n.panels) == 0 {
			w = d.placeholder()
		} else if g := d.groups[n]; g != nil {
			w = g
		}
		if w == nil {
			return true
		}
		wr := d.rectOf(w)
		if contains(wr, pos) {
			hit, r = n, wr
			return false
		}
		return true
	})
	// A tab strip, even along the dock's edge.
	if g := d.groups[hit]; g != nil && hit != nil && pos.Y < r.Y+g.header() {
		hr := d.rectOf(g.tabs)
		hr.H = max(hr.H, g.header())
		i := g.gapAt(pos.X - hr.X)
		x := hr.X + g.gapX(i)
		return zone{target{group: hit, side: Tab, index: i}, gfx.Rect{X: x - 2, Y: hr.Y, W: 4, H: hr.H}}, true
	}
	// The dock's edges.
	switch {
	case pos.X < edgeZone:
		s := physical(true)
		return zone{target{side: s}, strip(b, s)}, true
	case pos.X >= b.W-edgeZone:
		s := physical(false)
		return zone{target{side: s}, strip(b, s)}, true
	case pos.Y < edgeZone:
		return zone{target{side: Top}, strip(b, Top)}, true
	case pos.Y >= b.H-edgeZone:
		return zone{target{side: Bottom}, strip(b, Bottom)}, true
	}
	// Just inside the edge of a center area with panels: beside the
	// whole area.
	if z, ok := d.areaEdge(pos, ids, strip, physical); ok {
		return z, true
	}
	if hit == nil {
		return zone{}, false
	}
	if g := d.groups[hit]; g != nil {
		own := true // every panel of the group is dragged
		for _, id := range hit.panels {
			own = own && contains1(ids, id)
		}
		body := gfx.Rect{X: r.X, Y: r.Y + g.header(), W: r.W, H: r.H - g.header()}
		fx, fy := (pos.X-body.X)/body.W, (pos.Y-body.Y)/body.H
		if fx > 0.25 && fx < 0.75 && fy > 0.25 && fy < 0.75 {
			return zone{target{group: hit, side: Tab, index: len(hit.panels)}, r}, true
		}
		if own {
			return zone{}, false // beside itself
		}
		s := nearest(fx, fy, physical)
		if d.m.inCenter(hit) { // the two halves the split makes
			return zone{target{group: hit, side: s, inside: true}, half(r, s, rtl)}, true
		}
		return zone{target{group: hit, side: s}, strip(r, s)}, true
	}
	// The empty center: its sides, and with documents its middle, which
	// opens the panels there.
	fx, fy := (pos.X-r.X)/r.W, (pos.Y-r.Y)/r.H
	if d.opt.Documents && fx > 0.25 && fx < 0.75 && fy > 0.25 && fy < 0.75 {
		return zone{target{group: hit, side: Tab}, r}, true
	}
	s := nearest(fx, fy, physical)
	return zone{target{group: hit, side: s}, strip(r, s)}, true
}

// areaEdge returns the zone beside the whole center area for a point
// within edgeZone of the edge of an area that holds panels other than
// ids, the ones dragged.
func (d *Dock) areaEdge(pos gfx.Point, ids []string, strip func(gfx.Rect, Side) gfx.Rect, physical func(bool) Side) (zone, bool) {
	c := d.m.centerNode()
	if !d.opt.Documents || c == nil || c.leaf() && len(c.panels) == 0 {
		return zone{}, false
	}
	var w widget.Widget
	if p := d.splits[c]; p != nil {
		w = p
	} else if g := d.groups[c]; g != nil {
		w = g
	} else {
		return zone{}, false
	}
	others := !walk(c, func(n *node) bool {
		return !slices.ContainsFunc(n.panels, func(id string) bool { return !contains1(ids, id) })
	})
	a := d.rectOf(w)
	if !others || !contains(a, pos) { // others: else beside itself
		return zone{}, false
	}
	var s Side
	switch {
	case pos.X < a.X+edgeZone:
		s = physical(true)
	case pos.X >= a.X+a.W-edgeZone:
		s = physical(false)
	case pos.Y < a.Y+edgeZone:
		s = Top
	case pos.Y >= a.Y+a.H-edgeZone:
		s = Bottom
	default:
		return zone{}, false
	}
	return zone{target{group: c, side: s}, strip(a, s)}, true
}

// half returns the half of r on side s.
func half(r gfx.Rect, s Side, rtl bool) gfx.Rect {
	switch {
	case s == Top:
		r.H /= 2
	case s == Bottom:
		r.Y, r.H = r.Y+r.H/2, r.H/2
	case (s == Start) != rtl:
		r.W /= 2
	default:
		r.X, r.W = r.X+r.W/2, r.W/2
	}
	return r
}

// nearest returns the side of a box whose edge is nearest to the point
// at fractions fx, fy of its width and height.
func nearest(fx, fy float64, physical func(left bool) Side) Side {
	dl, dr, dt, db := fx, 1-fx, fy, 1-fy
	m := min(dl, dr, dt, db)
	switch m {
	case dl:
		return physical(true)
	case dr:
		return physical(false)
	case dt:
		return Top
	}
	return Bottom
}

func contains(r gfx.Rect, p gfx.Point) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.W && p.Y < r.Y+r.H
}

func contains1(s []string, v string) bool { return indexOf(s, v) >= 0 }

// rectOf returns w's rectangle in the dock's coordinates.
func (d *Dock) rectOf(w widget.Widget) gfx.Rect {
	wr, dr := w.WidgetBase().WindowRect(), d.WindowRect()
	return gfx.Rect{X: wr.X - dr.X, Y: wr.Y - dr.Y, W: wr.W, H: wr.H}
}

// gapAt returns the gap between tabs nearest x (the tab bar's
// coordinates), from 0 to Len.
func (g *groupView) gapAt(x float64) int {
	n := g.tabs.Len()
	for i := range n {
		r := g.tabs.TabRect(i)
		mid := r.X + r.W/2
		if g.Direction() == widget.DirRTL {
			if x > mid {
				return i
			}
		} else if x < mid {
			return i
		}
	}
	return n
}

// gapX returns the x of gap i in the tab bar's coordinates.
func (g *groupView) gapX(i int) float64 {
	n := g.tabs.Len()
	rtl := g.Direction() == widget.DirRTL
	switch {
	case n == 0:
		return 0
	case i < n && !rtl:
		return g.tabs.TabRect(i).X
	case i < n:
		r := g.tabs.TabRect(i)
		return r.X + r.W
	case !rtl:
		r := g.tabs.TabRect(n - 1)
		return r.X + r.W
	}
	return g.tabs.TabRect(n - 1).X
}

// present returns the panels of ids the Dock still has: RemovePanel may
// run during a drag.
func (d *Dock) present(ids []string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return d.panels[id] == nil })
}

// DragOver shows where a drag of this dock's panels would go, and
// refuses any other drag (widget.DragTarget).
func (d *Dock) DragOver(dr *widget.Drag, pos gfx.Point) window.DragAction {
	it, ok := dr.Items.(*dragItems)
	if !ok || it.d != d {
		return window.DragNone
	}
	ids := d.present(it.ids)
	z, ok := d.zoneAt(pos, ids)
	if len(ids) == 0 || !ok || !d.m.allows(z.t) {
		d.ind.set(gfx.Rect{})
		return window.DragNone
	}
	d.ind.set(z.rect)
	return window.DragMove
}

// DragLeave hides the indicator (widget.DragTarget).
func (d *Dock) DragLeave(*widget.Drag) { d.ind.set(gfx.Rect{}) }

// DragDrop moves the dragged panels where DragOver showed
// (widget.DragTarget).
func (d *Dock) DragDrop(dr *widget.Drag, pos gfx.Point, _ window.DragAction) {
	d.ind.set(gfx.Rect{})
	it, ok := dr.Items.(*dragItems)
	if !ok || it.d != d {
		return
	}
	ids := d.present(it.ids)
	z, ok := d.zoneAt(pos, ids)
	if len(ids) == 0 || !ok {
		return
	}
	title := ""
	if p := d.panels[it.sel]; p != nil {
		title = p.Title
	}
	msg := fmt.Sprintf(d.str("%s moved to %s"), title, sideName(z.t.side))
	if z.t.side == Tab {
		msg = fmt.Sprintf(d.str("%s moved"), title)
	}
	d.userMove(func() bool {
		if !d.m.drop(it.ids, it.sel, z.t) {
			return false
		}
		d.activate(it.sel)
		return true
	}, msg)
}

// indicator paints where a dragged panel would go, over the dock's
// other widgets; it is invisible to the pointer.
type indicator struct {
	widget.Base
	r gfx.Rect
}

func (in *indicator) set(r gfx.Rect) {
	if in.r != r {
		in.r = r
		in.Invalidate()
	}
}

// HitTest makes the indicator invisible to the pointer.
func (in *indicator) HitTest(gfx.Point) bool { return false }

// Measure takes the whole dock (widget.Widget).
func (in *indicator) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: c.MaxW, H: c.MaxH})
}

// Arrange has nothing to place (widget.Widget).
func (in *indicator) Arrange() {}

// Paint fills the target area with the accent at low alpha and
// outlines it (widget.Widget).
func (in *indicator) Paint(p *widget.Painter) {
	if in.r.Empty() {
		return
	}
	a := p.Theme.Accent
	p.FillRound(in.r, p.Theme.Radius, a.WithAlpha(60))
	p.StrokeRound(in.r, p.Theme.Radius, 2, a)
}

// Event is not used (widget.Widget).
func (in *indicator) Event(widget.Event) bool { return false }
