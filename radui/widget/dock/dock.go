package dock

import (
	"fmt"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Panel is one dockable panel. The Dock keeps it wherever the user puts
// it; Content moves with it between groups (and windows), keeping its
// state. Open popups of it close and the focus leaves it as it moves.
type Panel struct {
	// ID names the panel in a Layout: unique in its Dock, 1 to
	// MaxIDLen bytes.
	ID string
	// Title is the tab's title, and a floating window's.
	Title string
	// Icon is drawn before the title; nil for none.
	Icon widget.Icon
	// Content is what the panel shows.
	Content widget.Widget
	// NoClose gives the panel no Close command, and its group's tabs
	// no close buttons while it is in the group.
	NoClose bool
	// NoFloat keeps the panel docked: it is not floated.
	NoFloat bool
	// OnClose, if set, is called when the user closes the panel; false
	// keeps it open. Dock.Close does not call it.
	OnClose func() bool
}

// Dock lays out Panels in tab groups and splits around an optional
// center widget, and lets the user move them. Make one with New; use it
// from the UI goroutine.
//
// A panel moves by dragging its tab, or a whole group by its grip (the
// handle at the start of the group's header), onto a group's tab strip
// (a tab, at the gap under the pointer), onto a group's body (its middle
// adds a tab, its outer quarters split that side), onto the center's
// sides, or to within 16 logical pixels of the dock's edge (a new group
// along that whole edge). A tinted area shows where it goes. Every move
// is also a command in the group's menu (the "⋯" button at the end of
// its header, also Shift+F10 or the Menu key on a tab), and F6 and
// Shift+F6 move the focus between the groups and the center. With
// Options.AutoHide panels can also be unpinned to strips along the
// sides, from which they slide out (the package documentation says
// more).
type Dock struct {
	widget.Base
	// OnChange is called after the user changed the layout (a move, a
	// resize, a close), so the app can save it. The methods below do
	// not call it.
	OnChange func()

	m      *model
	panels map[string]*Panel
	order  []*Panel
	def    Layout
	opt    Options
	lim    limits

	tree   widget.Widget        // the built widgets of m.root
	groups map[*node]*groupView // the groups as built
	splits map[*node]*splitView
	ind    *indicator
	focus  int // the group F6 moved to last

	// Auto-hide: the strips as built (stripSides' order; nil when
	// empty), the panel that is out (nil: none), and how far out it
	// is, from 0 to 1, while slideStop can stop its way there.
	strips    [3]*strip
	fly       *flyout
	slide     float64
	slideStop func()

	floats  map[*floatWin]*floatView // the floating windows as shown
	pending bool                     // a float waits for its window to open
	retry   time.Duration            // the wait before openFloats runs again
	// retryCancel drops the waiting run of openFloats (nil: none),
	// which is on retryRoot, on the next frame when retryNow; runs
	// check retryGen.
	retryCancel func()
	retryRoot   *widget.Root
	retryNow    bool
	retryGen    int
	trying      *floatWin                     // the float floatPanels opens
	lastWin     map[string]widget.SavedWindow // a panel's last own floating window
	home        *widget.Root                  // the Root the Dock joined last
}

// New returns a Dock of panels laid out as def; panels def does not
// name start closed. It panics on programmer errors: a nil panel, an
// empty, too long or repeated ID, or a def that SetLayout would refuse.
func New(panels []*Panel, def Layout, opt *Options) *Dock {
	d := &Dock{panels: map[string]*Panel{}, def: cloneLayout(def),
		floats: map[*floatWin]*floatView{}, lastWin: map[string]widget.SavedWindow{}}
	if opt != nil {
		d.opt = *opt
	}
	d.lim = d.opt.limits()
	ids := make([]string, 0, len(panels))
	for _, p := range panels {
		switch {
		case p == nil:
			panic("dock: nil Panel")
		case p.ID == "" || len(p.ID) > MaxIDLen:
			panic(fmt.Sprintf("dock: Panel ID %q is empty or too long", p.ID))
		case d.panels[p.ID] != nil:
			panic(fmt.Sprintf("dock: Panel ID %q repeated", p.ID))
		}
		d.panels[p.ID] = p
		d.order = append(d.order, p)
		ids = append(ids, p.ID)
	}
	d.m = newModel(ids, d.opt.Center != nil)
	d.m.noFloat = d.opt.NoFloat
	d.m.autoHide = d.opt.AutoHide
	if err := d.m.apply(&def, d.lim); err != nil {
		panic(fmt.Sprintf("dock: default layout: %v", err))
	}
	d.m.def = &d.def
	d.ind = &indicator{}
	d.rebuild()
	return d
}

// cloneLayout returns a deep copy of l.
func cloneLayout(l Layout) Layout {
	out := l
	out.Root = cloneNode(l.Root)
	out.Floating = slices.Clone(l.Floating)
	for i := range out.Floating {
		out.Floating[i].Group = cloneNode(l.Floating[i].Group)
	}
	out.Closed = slices.Clone(l.Closed)
	return out
}

func cloneNode(n Node) Node {
	out := n
	out.Panels = slices.Clone(n.Panels)
	out.Unpinned = slices.Clone(n.Unpinned)
	out.Children = make([]Node, len(n.Children))
	for i := range n.Children {
		out.Children[i] = cloneNode(n.Children[i])
	}
	if len(out.Children) == 0 {
		out.Children = nil
	}
	return out
}

// Layout returns the current layout, with the sizes the user gave the
// areas.
func (d *Dock) Layout() Layout {
	d.syncSizes()
	return d.m.layout()
}

// SetLayout restores l. On error nothing changes: ErrBadLayout for a
// layout it refuses (a Version above LayoutVersion, two centers, a
// center with panels, a floating group with splits), ErrTooLarge for
// one over the limits. Unknown panel IDs are dropped, the first of a
// repeated one kept, bad sizes reset, and panels l does not name go
// where the default layout puts them.
func (d *Dock) SetLayout(l Layout) error {
	if err := d.m.apply(&l, d.lim); err != nil {
		return err
	}
	d.rebuildTree(true)
	return nil
}

// ResetLayout goes back to the default layout New was given.
func (d *Dock) ResetLayout() {
	def := cloneLayout(d.def)
	if err := d.m.apply(&def, d.lim); err == nil {
		d.rebuildTree(true)
	}
}

// Panel returns the panel with ID id, or nil.
func (d *Dock) Panel(id string) *Panel { return d.panels[id] }

// Shown reports whether panel id is open: docked, auto-hidden or
// floating.
func (d *Dock) Shown(id string) bool { return d.m.shown(id) }

// Show opens panel id where it was last, or selects its tab when it is
// open, and reports whether the panel exists. An auto-hidden panel
// slides out and takes the keyboard focus, when the Dock is in a Root,
// as it goes away once the focus is elsewhere: do not show one unasked
// while the user types or a dialog is open.
func (d *Dock) Show(id string) bool {
	if d.panels[id] == nil {
		return false
	}
	d.syncSizes()
	if d.m.show(id) {
		d.rebuild()
	}
	if d.m.hidden(id) {
		d.reveal(id)
		return true
	}
	if g := d.m.group(id); g != nil && g.sel != id {
		g.sel = id
		d.rebuild()
	}
	return true
}

// Close closes panel id without asking its OnClose, and reports
// whether it was open.
func (d *Dock) Close(id string) bool {
	d.syncSizes()
	if !d.m.close(id) {
		return false
	}
	d.rebuild()
	return true
}

// Move puts panel id beside panel next's group (side Start, End, Top or
// Bottom), or into it as the tab after next (Tab); with next "" it goes
// along the dock's edge on side. It reports whether the panel moved.
func (d *Dock) Move(id, next string, side Side) bool {
	d.syncSizes()
	if !d.m.move(id, next, side) {
		return false
	}
	d.rebuild()
	return true
}

// SetTitle changes panel id's title, on its tab and window.
func (d *Dock) SetTitle(id, title string) {
	p := d.panels[id]
	if p == nil || p.Title == title {
		return
	}
	p.Title = title
	for _, g := range d.groups {
		if i := slices.Index(g.ids, id); i >= 0 && i < g.tabs.Len() {
			g.tabs.SetTitle(i, title)
		}
	}
	if t := d.stripTab(id); t != nil {
		t.s.Relayout()
		t.Invalidate()
	}
	if d.fly != nil {
		d.fly.Invalidate()
	}
	for _, fv := range d.floats {
		fv.setTitle(d)
	}
}

// changed tells the app the user changed the layout.
func (d *Dock) changed() {
	if d.OnChange != nil {
		d.OnChange()
	}
}

// userMove runs a move the user asked for: it reads the sizes, applies
// fn to the model, and when fn reports a change rebuilds, calls
// OnChange and announces msg.
func (d *Dock) userMove(fn func() bool, msg string) bool {
	d.syncSizes()
	if !fn() {
		return false
	}
	d.rebuild()
	d.changed()
	if r := d.Root(); r != nil && msg != "" {
		r.Announce(msg, a11y.Polite)
	}
	return true
}

// syncSizes reads the sizes the user gave the splits' areas, and the
// floating windows' placements, into the model, before it changes.
func (d *Dock) syncSizes() {
	for _, fv := range d.floats {
		fv.record()
	}
	for _, sp := range d.splits {
		if len(sp.kids) != sp.p.Len() {
			continue
		}
		sizes := sp.p.Sizes()
		scale := sp.scale(sizes)
		for i, s := range sizes {
			switch {
			case i == sp.forced:
			case sp.kids[i].fill:
				sp.kids[i].size = s * scale
			default:
				sp.kids[i].size = s
			}
		}
	}
}

// rebuild makes the widgets for the model's tree again: Panes for the
// splits, a groupView for each group, and the center.
func (d *Dock) rebuild() { d.rebuildTree(false) }

// rebuildTree is rebuild; away also puts the flyout away.
func (d *Dock) rebuildTree(away bool) {
	// The focus survives: on a widget that is in the new tree too (a
	// panel's content, the center), on the header of the group that
	// now holds the panel whose header had it, or on the strip tab of
	// the panel whose content had it.
	r := d.Root()
	var focus widget.Widget
	headerOf, contentOf := "", ""
	if r != nil {
		focus = r.Focus()
		for _, p := range d.order {
			if focus != nil && p.Content != nil && isIn(focus, p.Content) {
				contentOf = p.ID
				break
			}
		}
		if g := d.focusedGroup(); g != nil {
			headerOf = g.n.sel
		} else if t := d.focusedStripTab(); t != nil {
			headerOf = t.id
		} else if f := d.fly; f != nil && focus != nil && isIn(focus, f) && (f.body == nil || !isIn(focus, f.body)) {
			headerOf = f.id // a button of the flyout's header
		}
	}
	defer func() {
		if r == nil || focus == nil || r.Focus() != nil {
			return
		}
		if headerOf != "" {
			if t := d.stripTab(headerOf); t != nil && t.Root() == r {
				r.SetFocus(t)
				return
			}
			if g := d.groups[d.m.group(headerOf)]; g != nil && g.Root() == r {
				r.SetFocus(g.tabs)
				return
			}
		}
		if focus.WidgetBase().Root() == r {
			r.SetFocus(focus)
		} else if contentOf != "" {
			d.focusStripTab(contentOf)
		}
	}()
	d.dockNoFloat()
	if f := d.fly; f != nil && (away || !d.m.hidden(f.id) || d.m.group(f.id).edge != f.side) {
		d.dropFlyout() // put away, pinned, closed or on another strip
	}
	d.groups = map[*node]*groupView{}
	d.splits = map[*node]*splitView{}
	d.tree = d.build(d.m.root)
	d.buildStrips()
	d.setKids()
	d.syncFloats()
}

// setKids makes the Dock's children the tree, the flyout, the strips
// (over the flyout, which slides out from under them) and the drop
// indicator.
func (d *Dock) setKids() {
	var kids []widget.Widget
	if d.tree != nil {
		kids = append(kids, d.tree)
	}
	if d.fly != nil {
		kids = append(kids, d.fly)
	}
	for _, s := range d.strips {
		if s != nil {
			kids = append(kids, s)
		}
	}
	d.SetChildren(append(kids, d.ind)...)
	d.Relayout()
}

// splitView is a split as built: its Panes, the areas that have one (an
// area whose panels are all auto-hidden has none), the pane made Fill
// because none of them was (-1: none), and whether an area left out is
// a Fill one.
type splitView struct {
	p          *widget.Panes
	kids       []*node
	forced     int
	fillHidden bool
}

// scale returns what the Fill areas' sizes, which are shares, are
// multiplied by when they are taken from the Panes. Moving a divider
// turns the shares of a Panes into pixels; beside a hidden Fill area the
// shown ones must keep their total, or pinning it would give it next to
// nothing.
func (sp *splitView) scale(sizes []float64) float64 {
	if !sp.fillHidden {
		return 1
	}
	var was, now float64
	for i, s := range sizes {
		if k := sp.kids[i]; i != sp.forced && k.fill {
			if k.size == 0 {
				was++
			} else {
				was += k.size
			}
			now += s
		}
	}
	if was == 0 || now == 0 {
		return 1
	}
	return was / now
}

// paneMin is the smallest a docked area can be made, in logical pixels.
const paneMin = 48

func (d *Dock) build(n *node) widget.Widget {
	if n.leaf() {
		if n.center {
			if d.opt.Center != nil {
				return d.opt.Center
			}
			return widget.NewSpacer()
		}
		if len(n.pinned()) == 0 {
			return nil
		}
		g := newGroupView(d, n)
		d.groups[n] = g
		return g
	}
	sp := &splitView{forced: -1}
	panes := make([]widget.Pane, 0, len(n.kids))
	fill, center := false, -1
	for _, k := range n.kids {
		w := d.build(k)
		if w == nil {
			sp.fillHidden = sp.fillHidden || k.fill
			continue
		}
		if firstLeafCenter(k) {
			center = len(panes)
		}
		fill = fill || k.fill
		panes = append(panes, widget.Pane{Widget: w, Size: k.size, Fill: k.fill, Min: paneMin})
		sp.kids = append(sp.kids, k)
	}
	switch len(panes) {
	case 0:
		return nil
	case 1:
		return panes[0].Widget
	}
	if !fill {
		sp.forced = len(panes) - 1
		if center >= 0 {
			sp.forced = center
		}
		panes[sp.forced].Fill, panes[sp.forced].Size = true, 0
	}
	sp.p = widget.NewPanes(n.axis, panes...)
	sp.p.OnChange = d.changed
	d.splits[n] = sp
	return sp.p
}

// Measure takes the room it is given (widget.Widget).
func (d *Dock) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: c.MaxW, H: c.MaxH})
}

// Arrange gives the strips their sides, the tree the room between
// them, the flyout its part of that and the drop indicator the whole
// dock (widget.Widget).
func (d *Dock) Arrange() {
	b := d.Bounds()
	content := d.contentRect()
	if d.tree != nil {
		d.tree.WidgetBase().SetRect(content)
	}
	if d.fly != nil {
		d.fly.SetRect(d.flyRect(content))
	}
	th := d.stripSize()
	for _, s := range d.strips {
		switch {
		case s == nil:
		case s.side == Bottom:
			s.SetRect(gfx.Rect{X: content.X, Y: b.H - th, W: content.W, H: th})
		case d.left(s.side):
			s.SetRect(gfx.Rect{W: th, H: b.H})
		default:
			s.SetRect(gfx.Rect{X: b.W - th, W: th, H: b.H})
		}
	}
	d.ind.SetRect(gfx.Rect{W: b.W, H: b.H})
	// A float waiting for the window opens at once when the window is
	// shown; while it is hidden a run waits with the backoff of
	// openFloats (one waiting on this Root already stands).
	if r := d.Root(); d.pending && r != nil {
		if w := r.Window(); w == nil || w.Visible() {
			d.retryFloats(0)
		} else {
			d.retryFloats(max(d.retry, retryMin))
		}
	}
}

// contentRect returns the room the strips leave.
func (d *Dock) contentRect() gfx.Rect {
	b := d.Bounds()
	th := d.stripSize()
	for _, s := range d.strips {
		switch {
		case s == nil:
		case s.side == Bottom:
			b.H -= th
		default:
			b.W -= th
			if d.left(s.side) {
				b.X += th
			}
		}
	}
	b.W, b.H = max(0, b.W), max(0, b.H)
	return b
}

// Paint draws nothing of its own (widget.Widget).
func (d *Dock) Paint(*widget.Painter) {}

// Event handles F6, Shift+F6 and the group menu keys (widget.Widget).
func (d *Dock) Event(e widget.Event) bool {
	k, ok := e.(*widget.KeyEvent)
	if !ok || !k.Pressed {
		return false
	}
	mods := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch {
	case k.Key == window.KeyF6 && (mods == 0 || mods == window.ModShift):
		return d.cycleFocus(mods == window.ModShift)
	case k.Key == window.KeyMenu && mods == 0, k.Key == window.KeyF10 && mods == window.ModShift:
		if g := d.focusedGroup(); g != nil {
			g.openMenu()
			return true
		}
	}
	return false
}

// area is a stop of F6: the widget the focus is in when it is in the
// area, and the one F6 focuses.
type area struct{ in, to widget.Widget }

// areas returns the stops of F6: the start strip, then in tree order
// each group (its tab bar takes the focus) and the center when it can
// take the focus, then the end and bottom strips.
func (d *Dock) areas() []area {
	var out []area
	strip := func(s *strip) {
		if s != nil {
			out = append(out, area{s, s.tabs[0]})
		}
	}
	strip(d.strips[0])
	walk(d.m.root, func(n *node) bool {
		switch {
		case !n.leaf():
		case n.center:
			if c := d.opt.Center; c != nil && firstFocusable(c) != nil {
				out = append(out, area{c, firstFocusable(c)})
			}
		default:
			if g := d.groups[n]; g != nil {
				out = append(out, area{g, g.tabs})
			}
		}
		return true
	})
	strip(d.strips[1])
	strip(d.strips[2])
	return out
}

// cycleFocus moves the focus to the next (or previous) area.
func (d *Dock) cycleFocus(back bool) bool {
	r := d.Root()
	as := d.areas()
	if r == nil || len(as) == 0 {
		return false
	}
	cur := -1
	if f := r.Focus(); f != nil {
		if d.fly != nil && isIn(f, d.fly) {
			// The flyout counts as its strip.
			if t := d.stripTab(d.fly.id); t != nil {
				f = t
			}
		}
		for i, a := range as {
			if isIn(f, a.in) {
				cur = i
				break
			}
		}
	}
	next := 0
	switch {
	case cur < 0 && back:
		next = len(as) - 1
	case cur >= 0 && back:
		next = (cur - 1 + len(as)) % len(as)
	case cur >= 0:
		next = (cur + 1) % len(as)
	}
	r.SetFocus(as[next].to)
	return true
}

// firstFocusable returns w, or the first widget in it, that can take
// the focus, or nil.
func firstFocusable(w widget.Widget) widget.Widget {
	if w.WidgetBase().Focusable() {
		return w
	}
	for _, c := range w.WidgetBase().Children() {
		if f := firstFocusable(c); f != nil {
			return f
		}
	}
	return nil
}

// isIn reports whether w is a or inside it.
func isIn(w, a widget.Widget) bool {
	for ; w != nil; w = w.WidgetBase().Parent() {
		if w == a {
			return true
		}
	}
	return false
}

// focusedGroup returns the group whose header holds the focus, or nil.
func (d *Dock) focusedGroup() *groupView {
	r := d.Root()
	if r == nil || r.Focus() == nil {
		return nil
	}
	for _, g := range d.groups {
		if isIn(r.Focus(), g.tabs) {
			return g
		}
	}
	return nil
}

// closeByUser closes panel id as its close button does: OnClose may
// refuse.
func (d *Dock) closeByUser(id string) {
	p := d.panels[id]
	if p == nil || p.NoClose {
		return
	}
	if p.OnClose != nil && !p.OnClose() {
		return
	}
	side := Tab // the strip it is closed from
	if d.m.hidden(id) {
		side = d.m.group(id).edge
	}
	d.userMove(func() bool { return d.m.close(id) }, fmt.Sprintf(d.str("%s closed"), p.Title))
	if r := d.Root(); side != Tab && r != nil && r.Focus() == nil {
		d.focusAfterClose(side)
	}
}

// focusAfterClose gives the focus, which a panel closed from side's
// strip or flyout took with it, to the strip, else to the first area.
func (d *Dock) focusAfterClose(side Side) {
	r := d.Root()
	for i, s := range d.strips {
		if s != nil && stripSides[i] == side {
			r.SetFocus(s.tabs[0])
			return
		}
	}
	if as := d.areas(); len(as) > 0 {
		r.SetFocus(as[0].to)
	}
}

// str returns s; a hook for translated strings.
func (d *Dock) str(s string) string { return s }

// sideName names side for announcements, as the menu does.
func sideName(s Side) string {
	switch s {
	case Start:
		return "the start"
	case End:
		return "the end"
	case Top:
		return "the top"
	case Bottom:
		return "the bottom"
	}
	return "a tab"
}

// moveToEdge moves panel id along the dock's edge on side, from the
// group menu.
func (d *Dock) moveToEdge(id string, side Side) {
	p := d.panels[id]
	if p == nil {
		return
	}
	d.userMove(func() bool { return d.m.move(id, "", side) }, fmt.Sprintf(d.str("%s moved to %s"), p.Title, sideName(side)))
}
