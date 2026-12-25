package dock

import (
	"fmt"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// groupView shows one tab group: a header with a grip, the TabBar and
// a menu button, and below it the selected panel's content.
type groupView struct {
	widget.Base
	d     *Dock
	n     *node
	grip  *grip
	tabs  *widget.TabBar
	menu  *widget.Button
	body  widget.Widget
	shown string   // the panel body is of
	ids   []string // the panels on the tabs: n's, without the auto-hidden
}

func newGroupView(d *Dock, n *node) *groupView {
	g := &groupView{d: d, n: n, ids: slices.Clone(n.pinned())}
	g.grip = &grip{g: g}
	g.tabs = widget.NewTabBar()
	g.tabs.Reorderable = true
	anyNoClose := false
	for _, id := range g.ids {
		p := d.panels[id]
		i := g.tabs.Add(p.Title)
		if p.Icon != nil {
			g.tabs.SetIcon(i, p.Icon)
		}
		if p.Modified {
			g.tabs.SetModified(i, true)
		}
		anyNoClose = anyNoClose || p.NoClose
	}
	// The bar has close buttons on every tab or on none: none when a
	// panel of the group cannot close (the menu still closes the others).
	g.tabs.NoClose = anyNoClose
	if i := indexOf(g.ids, n.sel); i >= 0 {
		g.tabs.Select(i)
	}
	g.tabs.OnSelect = func(i int) {
		if i >= 0 && i < len(g.ids) {
			n.sel = g.ids[i]
			d.activate(n.sel)
			g.showBody()
			d.park()
			if f := d.m.floatOf(n); f != nil {
				f.active = n.sel
				if fv := d.floats[f]; fv != nil {
					fv.setTitle(d)
				}
			}
			d.changed()
		}
	}
	g.tabs.OnClose = func(i int) {
		if i >= 0 && i < len(g.ids) {
			d.closeByUser(g.ids[i])
		}
	}
	g.tabs.OnReorder = func(from, to int) {
		if from < 0 || from >= len(g.ids) || to < 0 || to >= len(g.ids) {
			return
		}
		id := g.ids[from]
		g.ids = slices.Insert(slices.Delete(g.ids, from, from+1), to, id)
		// The auto-hidden panels keep their places among the others.
		k := 0
		for i, q := range n.panels {
			if !n.hid(q) {
				n.panels[i] = g.ids[k]
				k++
			}
		}
		d.m.tidyUnpinned(n)
		d.changed()
	}
	g.tabs.OnDragOut = func(i int) *widget.Drag {
		if i < 0 || i >= len(g.ids) {
			return nil
		}
		return d.newDrag([]string{g.ids[i]}, g.ids[i])
	}
	g.menu = widget.NewButton("⋯", func() { g.openMenu() })
	g.menu.SetLabel("Panel menu")
	g.showBody()
	return g
}

// update brings a group view that a rebuild keeps up to date with its
// panels and the selected one.
func (g *groupView) update() {
	anyNoClose := false
	for i, id := range g.ids {
		p := g.d.panels[id]
		g.tabs.SetTitle(i, p.Title)
		g.tabs.SetIcon(i, p.Icon)
		g.tabs.SetModified(i, p.Modified)
		anyNoClose = anyNoClose || p.NoClose
	}
	g.tabs.NoClose = anyNoClose
	if i := indexOf(g.ids, g.n.sel); i >= 0 && i != g.tabs.Selected() {
		g.tabs.Select(i)
	}
	g.showBody()
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

// showBody puts the selected panel's content in the group.
func (g *groupView) showBody() {
	g.body, g.shown = nil, ""
	if p := g.d.panels[g.n.sel]; p != nil && p.Content != nil {
		g.body, g.shown = p.Content, p.ID
	}
	kids := []widget.Widget{g.grip, g.tabs, g.menu}
	if g.body != nil {
		kids = append(kids, g.body)
	}
	g.SetChildren(kids...)
	g.Relayout()
}

// header returns the header's height.
func (g *groupView) header() float64 {
	h := g.tabs.Measure(widget.Constraints{MaxW: math.Inf(1), MaxH: math.Inf(1)}).H
	return max(h, g.menu.Measure(widget.Constraints{MaxW: math.Inf(1), MaxH: math.Inf(1)}).H)
}

// Measure asks for the header and the body's size (widget.Widget).
func (g *groupView) Measure(c widget.Constraints) widget.Size {
	h := g.header()
	s := widget.Size{W: 120, H: h}
	if g.body != nil {
		b := widget.MeasureChild(g.body, widget.Constraints{MaxW: c.MaxW, MaxH: max(0, c.MaxH-h)})
		s.W, s.H = max(s.W, b.W), h+b.H
	}
	return c.Clamp(s)
}

// gripW is the grip's width in logical pixels.
const gripW = 14

// Arrange lays out the header, mirrored in a right-to-left layout, and
// gives the body the rest (widget.Widget).
func (g *groupView) Arrange() {
	b := g.Bounds()
	h := g.header()
	mw := g.menu.Measure(widget.Constraints{MaxW: b.W, MaxH: h}).W
	tw := max(0, b.W-gripW-mw)
	grip := gfx.Rect{W: gripW, H: h}
	tabs := gfx.Rect{X: gripW, W: tw, H: h}
	menu := gfx.Rect{X: gripW + tw, W: mw, H: h}
	if g.Direction() == widget.DirRTL {
		grip.X, tabs.X, menu.X = b.W-gripW, mw, 0
	}
	g.grip.SetRect(grip)
	g.tabs.SetRect(tabs)
	g.menu.SetRect(menu)
	if g.body != nil {
		g.body.WidgetBase().SetRect(gfx.Rect{Y: h, W: b.W, H: max(0, b.H-h)})
	}
}

// Paint draws the header's background and a line under it
// (widget.Widget).
func (g *groupView) Paint(p *widget.Painter) {
	if g.d.opt.Documents {
		g.d.noteFocus(g) // for Dock.ActiveDocument
	}
	t := p.Theme
	h := g.header()
	b := g.Bounds()
	p.Fill(gfx.Rect{W: b.W, H: h}, t.Surface)
	p.Fill(gfx.Rect{Y: h - 1, W: b.W, H: 1}, t.Border)
}

// Event is not used (widget.Widget).
func (g *groupView) Event(widget.Event) bool { return false }

// Access describes the group as a group named after its shown panel
// (widget.Accessible).
func (g *groupView) Access(c *widget.AccessContext) {
	name := ""
	if p := g.d.panels[g.n.sel]; p != nil {
		name = p.Title
	}
	c.Node.Role = a11y.RoleGroup
	c.Node.Name = name
}

// openMenu shows the group's menu below its menu button.
func (g *groupView) openMenu() {
	r := g.Root()
	id := g.n.sel
	p := g.d.panels[id]
	if r == nil || p == nil {
		return
	}
	d := g.d
	var items []*widget.MenuItem
	items = append(items, d.floatItem(id)...)
	items = append(items, d.centerItems(id)...)
	items = append(items, d.windowItem(id)...)
	if f := d.m.floatOf(g.n); f != nil {
		items = append(items, d.frameItems(f)...)
	}
	items = append(items, d.hideItems(g)...)
	for _, s := range []Side{Start, End, Top, Bottom} {
		s := s
		if !d.m.fits([]string{id}, id, d.edgeTarget(id, s)) {
			continue // past a limit: it would do nothing
		}
		items = append(items, &widget.MenuItem{Label: fmt.Sprintf(d.str("Move to %s"), titleSide(s)), Action: func() { d.moveToEdge(id, s) }})
	}
	items = append(items, d.linkItems(id)...)
	if !p.NoClose {
		items = append(items, &widget.MenuItem{Separator: true},
			&widget.MenuItem{Label: d.str("Close"), Action: func() { d.closeByUser(id) }})
	}
	r.PopupMenuAt(items, g.menu.WindowRect(), window.PopupBelow, nil)
}

// titleSide names side for a menu item.
func titleSide(s Side) string {
	switch s {
	case Start:
		return "Start"
	case End:
		return "End"
	case Top:
		return "Top"
	}
	return "Bottom"
}

// grip is the handle at the start of a group's header that drags the
// whole group.
type grip struct {
	widget.Base
	g     *groupView
	press gfx.Point
	down  bool
}

// Measure is the grip's width (widget.Widget).
func (gr *grip) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: gripW, H: 24})
}

// Arrange has nothing to place (widget.Widget).
func (gr *grip) Arrange() {}

// Paint draws two columns of dots (widget.Widget).
func (gr *grip) Paint(p *widget.Painter) {
	b := gr.Bounds()
	c := p.Theme.TextMuted
	for i := range 3 {
		y := b.H/2 - 6 + float64(i)*6
		p.FillCircle(b.W/2-2.5, y, 1.2, c)
		p.FillCircle(b.W/2+2.5, y, 1.2, c)
	}
}

// Event starts dragging the group once the pointer moves a few pixels
// with the button down (widget.Widget).
func (gr *grip) Event(e widget.Event) bool {
	pe, ok := e.(*widget.PointerEvent)
	if !ok {
		return false
	}
	switch pe.Kind {
	case widget.PointerDown:
		if pe.Button == window.ButtonLeft {
			gr.press, gr.down = pe.Pos, true
			if f := gr.g.d.m.floatOf(gr.g.n); f != nil {
				gr.g.d.raise(f)
			}
			return true
		}
	case widget.PointerMove:
		if gr.down && math.Hypot(pe.Pos.X-gr.press.X, pe.Pos.Y-gr.press.Y) > 4 {
			gr.down = false
			n := gr.g.n
			if r := gr.Root(); r != nil {
				r.BeginDrag(gr.g.d.newDrag(append([]string(nil), gr.g.ids...), n.sel))
			}
			return true
		}
	case widget.PointerUp, widget.PointerCancel:
		gr.down = false
	}
	return false
}
