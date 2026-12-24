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

	// Of a panel given to a Dock with Options.Group (linked.go): the Dock
	// it was given to last, and the one that holds it, which may have left
	// the Group since.
	home, in *Dock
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
// Shift+F6 move the focus between the groups and the center.
type Dock struct {
	widget.Base
	// OnChange is called after the user changed the layout (a move, a
	// resize, a close), so the app can save it. The methods below do
	// not call it on the Dock they are called on; with Options.Group it
	// is called on a linked Dock that a method (but not SetLayout) took
	// a panel from, gave one to or changed, and on both Docks when the
	// close of a window sends panels back.
	OnChange func()

	m      *model
	panels map[string]*Panel
	order  []*Panel
	def    Layout
	opt    Options
	lim    limits

	tree   widget.Widget        // the built widgets of m.root
	groups map[*node]*groupView // the groups as built
	splits map[*node]*widget.Panes
	ind    *indicator
	focus  int // the group F6 moved to last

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

	// Linked docks (linked.go). own are the panels New was given (less
	// those given to a later linked Dock), lent where the ones that went
	// to another Dock were. wanted is the last
	// SetLayout while nothing has changed since, when it named panels
	// (absent) that were nowhere.
	group   *Group
	own     map[string]*Panel
	lent    map[string]handOver
	wanted  *Layout
	absent  []string
	watched *widget.Root // whose AfterClose unwatch drops
	unwatch func()
	gone    bool // the Dock's window closed
}

// New returns a Dock of panels laid out as def; panels def does not
// name start closed. It panics on programmer errors: a nil panel, an
// empty, too long or repeated ID, or a def that SetLayout would refuse.
func New(panels []*Panel, def Layout, opt *Options) *Dock {
	d := &Dock{panels: map[string]*Panel{}, def: cloneLayout(def),
		floats: map[*floatWin]*floatView{}, lastWin: map[string]widget.SavedWindow{},
		own: map[string]*Panel{}, lent: map[string]handOver{}}
	if opt != nil {
		d.opt = *opt
	}
	d.lim = d.opt.limits()
	d.group = d.opt.Group
	ids := make([]string, 0, len(panels))
	for _, p := range panels {
		switch {
		case p == nil:
			panic("dock: nil Panel")
		case p.ID == "" || len(p.ID) > MaxIDLen:
			panic(fmt.Sprintf("dock: Panel ID %q is empty or too long", p.ID))
		case d.own[p.ID] != nil:
			panic(fmt.Sprintf("dock: Panel ID %q repeated", p.ID))
		}
		d.own[p.ID] = p
		if d.group != nil && d.group.onLoan(p) {
			continue // it stays in the linked Dock that borrowed it
		}
		d.panels[p.ID] = p
		d.order = append(d.order, p)
		ids = append(ids, p.ID)
	}
	d.m = newModel(ids, d.opt.Center != nil)
	d.m.noFloat = d.opt.NoFloat
	d.m.keepSel = d.group != nil
	if err := d.m.apply(&def, d.lim); err != nil {
		panic(fmt.Sprintf("dock: default layout: %v", err))
	}
	d.m.def = &d.def
	d.ind = &indicator{}
	if d.group != nil {
		d.claim(panels)
	}
	d.rebuild()
	if d.group != nil {
		d.group.join(d)
	}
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
//
// With Options.Group, a panel that l names and a linked Dock holds moves
// here, and a panel on loan here that l does not name goes back to its
// home. A panel of this Dock's own that is on loan and that l does not
// name stays where it is. So the windows of an app, each restoring its
// Dock's Layout, put every panel back in any order. A panel l names that no linked Dock has yet is taken when one
// that has it joins, unless this Dock has changed by then.
func (d *Dock) SetLayout(l Layout) error {
	if d.group != nil {
		return d.setLinkedLayout(l)
	}
	if err := d.m.apply(&l, d.lim); err != nil {
		return err
	}
	d.rebuild()
	return nil
}

// ResetLayout goes back to the default layout New was given. With
// Options.Group, the Dock's own panels come back from linked docks and
// those on loan to it go back.
func (d *Dock) ResetLayout() {
	if d.group != nil {
		d.resetLinked()
		return
	}
	def := cloneLayout(d.def)
	if err := d.m.apply(&def, d.lim); err == nil {
		d.rebuild()
	}
}

// Panel returns the panel with ID id, or nil: one New was given, or one
// on loan from a linked Dock.
//
// Every method that names one panel works on a panel New was given also
// while a linked Dock holds it (Options.Group).
func (d *Dock) Panel(id string) *Panel {
	if p := d.panels[id]; p != nil {
		return p
	}
	return d.own[id]
}

// Shown reports whether panel id is open: docked or floating.
func (d *Dock) Shown(id string) bool {
	if o := d.lentTo(id); o != nil {
		return o.Shown(id)
	}
	return d.m.shown(id)
}

// Show opens panel id where it was last, or selects its tab when it is
// open, and reports whether the panel exists. A panel a linked Dock
// holds is shown there, and that window raised.
func (d *Dock) Show(id string) bool {
	if o := d.lentTo(id); o != nil {
		g := o.m.group(id)
		was := g != nil && g.sel == id
		o.Show(id)
		if !was {
			o.changed()
		}
		o.activate()
		return true
	}
	if d.panels[id] == nil {
		return false
	}
	d.wanted = nil
	d.syncSizes()
	if d.m.show(id) {
		d.rebuild()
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
	if done, ok := d.follow(id, func(o *Dock) bool { return o.Close(id) }); ok {
		return done
	}
	d.wanted = nil
	d.syncSizes()
	if !d.m.close(id) {
		return false
	}
	d.rebuild()
	return true
}

// Move puts panel id beside panel next's group (side Start, End, Top or
// Bottom), or into it as the tab after next (Tab); with next "" it goes
// along the dock's edge on side. It reports whether the panel moved. With
// Options.Group it also brings here a panel that a linked Dock holds: one
// of this Dock's own, or one of theirs this Dock has no like ID for.
func (d *Dock) Move(id, next string, side Side) bool {
	if d.panels[id] == nil {
		return d.moveAcross(id, next, side)
	}
	d.wanted = nil
	d.syncSizes()
	if !d.m.move(id, next, side) {
		return false
	}
	d.rebuild()
	return true
}

// SetTitle changes panel id's title, on its tab and window.
func (d *Dock) SetTitle(id, title string) {
	p := d.Panel(id)
	if p == nil || p.Title == title {
		return
	}
	p.Title = title
	if o := d.lentTo(id); o != nil {
		d = o // shown there
	}
	for _, g := range d.groups {
		if i := slices.Index(g.n.panels, id); i >= 0 && i < g.tabs.Len() {
			g.tabs.SetTitle(i, title)
		}
	}
	for _, fv := range d.floats {
		fv.setTitle(d)
	}
}

// changed tells the app the user changed the layout.
func (d *Dock) changed() {
	d.wanted = nil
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
	for n, p := range d.splits {
		if len(n.kids) != p.Len() {
			continue
		}
		for i, s := range p.Sizes() {
			n.kids[i].size = s
		}
	}
}

// rebuild makes the widgets for the model's tree again: Panes for the
// splits, a groupView for each group, and the center.
func (d *Dock) rebuild() {
	// The focus survives: on a widget that is in the new tree too (a
	// panel's content, the center), or on the header of the group that
	// now holds the panel whose header had it.
	r := d.Root()
	var focus widget.Widget
	headerOf := ""
	if r != nil {
		focus = r.Focus()
		if g := d.focusedGroup(); g != nil {
			headerOf = g.n.sel
		}
	}
	defer func() {
		if r == nil || focus == nil || r.Focus() != nil {
			return
		}
		if headerOf != "" {
			if g := d.groups[d.m.group(headerOf)]; g != nil && g.Root() == r {
				r.SetFocus(g.tabs)
				return
			}
		}
		if focus.WidgetBase().Root() == r {
			r.SetFocus(focus)
		}
	}()
	d.dockNoFloat()
	d.groups = map[*node]*groupView{}
	d.splits = map[*node]*widget.Panes{}
	d.tree = d.build(d.m.root)
	kids := []widget.Widget{d.ind}
	if d.tree != nil {
		kids = []widget.Widget{d.tree, d.ind}
	}
	d.SetChildren(kids...)
	d.Relayout()
	d.syncFloats()
}

// paneMin is the smallest a docked area can be made, in logical pixels.
const paneMin = 48

func (d *Dock) build(n *node) widget.Widget {
	if n.leaf() {
		if n.center {
			if d.opt.Center != nil {
				return d.opt.Center
			}
			return nil
		}
		if len(n.panels) == 0 {
			return nil
		}
		g := newGroupView(d, n)
		d.groups[n] = g
		return g
	}
	panes := make([]widget.Pane, 0, len(n.kids))
	for _, k := range n.kids {
		w := d.build(k)
		if w == nil {
			w = widget.NewSpacer()
		}
		panes = append(panes, widget.Pane{Widget: w, Size: k.size, Fill: k.fill, Min: paneMin})
	}
	p := widget.NewPanes(n.axis, panes...)
	p.OnChange = d.changed
	d.splits[n] = p
	return p
}

// Measure takes the room it is given (widget.Widget).
func (d *Dock) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: c.MaxW, H: c.MaxH})
}

// Arrange gives the tree and the drop indicator the whole dock
// (widget.Widget).
func (d *Dock) Arrange() {
	b := d.Bounds()
	for _, k := range d.Children() {
		k.WidgetBase().SetRect(gfx.Rect{W: b.W, H: b.H})
	}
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

// areas returns the stops of F6 in tree order: each group (its tab bar
// takes the focus), and the center when it can take the focus.
func (d *Dock) areas() []area {
	var out []area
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
	d.userMove(func() bool { return d.m.close(id) }, fmt.Sprintf(d.str("%s closed"), p.Title))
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
