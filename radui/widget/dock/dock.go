package dock

import (
	"fmt"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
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
	// Document marks a document of a Dock with Options.Documents (without
	// it, this does nothing): it opens in the center area, and closing it
	// removes it from the Dock, as RemovePanel does, where another panel
	// stays closed for Show. A layout never drops an open document: one
	// it does not name goes to the center. Experimental: new in 0.6.
	Document bool
	// Modified shows a dot on the panel's tab, for unsaved changes;
	// change it with Dock.SetModified once the panel is in a Dock.
	// Experimental: new in 0.6.
	Modified bool

	// Of a panel given to a Dock with Options.Link (linked.go): the Dock
	// it was given to last, and the one that holds it, which may have left
	// the Link since.
	home, in *Dock
}

// Dock lays out Panels in tab groups and splits around an optional
// center widget, and lets the user move them. With Options.Documents the
// center area holds panels too (see the package's "Documents" section).
// Make one with New; use it from the UI goroutine.
//
// Panels float in windows of their own, or inside the dock's window
// with FloatWindowsOrInside where there are no windows to open.
//
// A panel moves by dragging its tab, or a whole group by its grip (the
// handle at the start of the group's header), onto a group's tab strip
// (a tab, at the gap under the pointer), onto a group's body (its middle
// adds a tab, its outer quarters split that side), onto the center's
// sides, or to within 16 logical pixels of the dock's edge (a new group
// along that whole edge). A floating window takes drops in the same
// way, so it can hold splits. A tinted area shows where it goes. Moves
// are also commands in the group's menu (the "⋯" button at the end of
// its header, also Shift+F10 or the Menu key on a tab), and F6 and
// Shift+F6 move the focus between the groups and the center. With
// Options.AutoHide panels can also be unpinned to strips along the
// sides, from which they slide out (the package documentation says
// more).
type Dock struct {
	widget.Base
	// OnChange is called after the user changed the layout (a move, a
	// resize, a close), so the app can save it. The methods below do
	// not call it on the Dock they are called on; with Options.Link it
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
	was    map[*node]*groupView // those of the last build, for build
	splits map[*node]*splitView
	ind    *indicator
	focus  int // the group F6 moved to last
	// With Options.Documents: the document used last, and the widget of
	// an empty center without Options.Center.
	active string
	blank  widget.Widget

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
	lastInside  map[string]FloatRect          // and its place inside the window
	seenFocus   widget.Widget                 // the focus watchFocus saw last
	parked      []widget.Widget               // the contents park holds
	home        *widget.Root                  // the Root the Dock joined last

	// Linked docks (linked.go). own are the panels New, AddPanel and
	// Options.NewPanel gave it (less those given to a later linked Dock),
	// lent where the ones that went to another Dock were. wanted is the
	// last SetLayout while nothing has changed since, when it named
	// panels (absent) that were nowhere. placed are the documents the
	// last SetLayout named that have been here since.
	link    *Link
	own     map[string]*Panel
	lent    map[string]handOver
	wanted  *Layout
	absent  []string
	placed  map[string]bool
	watched *widget.Root // whose AfterClose unwatch drops
	unwatch func()
	gone    bool // the Dock's window closed
}

// New returns a Dock of panels laid out as def; panels def does not
// name start closed, except documents, which go to the center. It
// panics on programmer errors: a nil panel, an empty, too long or
// repeated ID, or a def that SetLayout would refuse.
func New(panels []*Panel, def Layout, opt *Options) *Dock {
	d := &Dock{panels: map[string]*Panel{}, def: cloneLayout(def),
		floats: map[*floatWin]*floatView{}, lastWin: map[string]widget.SavedWindow{},
		lastInside: map[string]FloatRect{}, own: map[string]*Panel{}, lent: map[string]handOver{}}
	if opt != nil {
		d.opt = *opt
	}
	d.lim = d.opt.limits()
	d.link = d.opt.Link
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
		if d.link != nil && d.link.onLoan(p) {
			continue // it stays in the linked Dock that borrowed it
		}
		d.panels[p.ID] = p
		d.order = append(d.order, p)
	}
	if err := check(&def, d.lim); err != nil {
		panic(fmt.Sprintf("dock: default layout: %v", err))
	}
	// The default always fits, also with the center it left out and the
	// panels that are on loan now.
	all := d.newModel(panels)
	all.set(&def, d.lim)
	n := all.measure()
	d.lim.depth, d.lim.nodes, d.lim.floats = max(d.lim.depth, n.depth), max(d.lim.nodes, n.nodes), max(d.lim.floats, n.floats)
	d.m = d.newModel(d.order)
	d.m.lim = d.lim
	d.m.set(&def, d.lim)
	d.m.def = &d.def
	d.ind = &indicator{}
	treehook.OnPark(d, d.park)
	if d.link != nil {
		d.claim(panels)
	}
	d.rebuild()
	if d.link != nil {
		d.link.join(d)
	}
	return d
}

// newModel returns the model of a Dock of panels ps with d's Options, but
// for the limits.
func (d *Dock) newModel(ps []*Panel) *model {
	ids := make([]string, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	m := newModel(ids, d.opt.Center != nil || d.opt.Documents)
	m.noFloat = d.opt.Floating == FloatNone
	m.autoHide = d.opt.AutoHide
	m.keepSel = d.link != nil
	m.tabbed = d.opt.Documents
	for _, p := range ps {
		if p.Document && d.opt.Documents {
			m.docs[p.ID] = true
		}
	}
	return m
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
// center with panels without Options.Documents, or one in a floating
// window), ErrTooLarge for one over the limits, counting the center and
// the panels it leaves out. Unknown panel IDs are made by
// Options.NewPanel, else dropped, the first of a repeated one kept, bad
// sizes reset, and panels l does not name go where the default layout
// puts them (open documents to the center).
//
// With Options.Link, a panel that l names and a linked Dock holds moves
// here, and a panel on loan here that l does not name goes back to its
// home. A panel of this Dock's own that is on loan and that l does not
// name stays where it is. So the windows of an app, each restoring its
// Dock's Layout, put every panel back in any order. A document that a
// linked Dock's own layout put there stays there, and NewPanel makes this
// Dock's: two windows may have the same file open. A panel l names that
// is in no linked Dock yet, and that NewPanel does not make, is taken
// when one that has it joins, unless this Dock has changed by then.
func (d *Dock) SetLayout(l Layout) error {
	if d.link != nil {
		return d.setLinkedLayout(l, d.opt.NewPanel != nil)
	}
	if d.opt.NewPanel != nil {
		ids, err := d.missing(&l, nil)
		if err == nil {
			err = d.m.trial(&l, d.lim, ids)
		}
		if err != nil {
			return err
		}
		d.create(ids)
	}
	if err := d.m.apply(&l, d.lim); err != nil {
		return err
	}
	d.rebuildTree(true)
	return nil
}

// ResetLayout goes back to the default layout New was given. With
// Options.Link, the Dock's own panels come back from linked docks and
// those on loan to it go back.
func (d *Dock) ResetLayout() {
	if d.link != nil {
		d.resetLinked()
		return
	}
	def := cloneLayout(d.def)
	if err := d.m.apply(&def, d.lim); err == nil {
		d.rebuildTree(true)
	}
}

// Panel returns the panel with ID id, or nil: one of this Dock's own, or
// one on loan from a linked Dock.
//
// Every method that names one panel works on one of this Dock's own (from
// New, AddPanel or Options.NewPanel) also while a linked Dock holds it
// (Options.Link).
func (d *Dock) Panel(id string) *Panel {
	if p := d.panels[id]; p != nil {
		return p
	}
	return d.own[id]
}

// Shown reports whether panel id is open: docked, auto-hidden or
// floating.
func (d *Dock) Shown(id string) bool {
	if o := d.lentTo(id); o != nil {
		return o.Shown(id)
	}
	return d.m.shown(id)
}

// Show opens panel id where it was last, or selects its tab when it is
// open, and reports whether it is open now: not for an unknown panel.
// Where its last place would take the layout over the Options' limits, it
// is docked as a tab; it stays closed only when there is no group to join
// either. An auto-hidden panel slides out and takes the keyboard focus,
// when the Dock is in a Root, as it goes away once the focus is
// elsewhere: do not show one unasked while the user types or a dialog is
// open. A panel a linked Dock holds is shown there, and that window
// raised.
func (d *Dock) Show(id string) bool {
	if o := d.lentTo(id); o != nil {
		g := o.m.group(id)
		was := g != nil && g.sel == id
		done := o.Show(id)
		if !was {
			o.changed()
		}
		o.raiseWindow()
		return done
	}
	if d.panels[id] == nil {
		return false
	}
	d.touched()
	d.syncSizes()
	if d.m.show(id) {
		d.rebuild()
	}
	g := d.m.group(id)
	if g == nil {
		return false
	}
	if g.hid(id) {
		d.reveal(id)
		return true
	}
	if f := d.m.floatOf(g); f != nil {
		f.active = id
		if fv := d.floats[f]; fv != nil {
			fv.setTitle(d)
			d.raise(f)
		}
	}
	if g.sel != id {
		g.sel = id
		d.rebuild()
	}
	d.activate(id)
	return true
}

// Close closes panel id without asking its OnClose, and reports
// whether it was open. A Document is removed (RemovePanel).
func (d *Dock) Close(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.Close(id) }); ok {
		return done
	}
	if d.isDoc(d.panels[id]) {
		return d.RemovePanel(id)
	}
	d.touched()
	d.syncSizes()
	if !d.m.close(id) {
		return false
	}
	d.rebuild()
	return true
}

// Move puts panel id beside panel next's group (side Start, End, Top or
// Bottom), or into it as the tab after next (Tab); with next "" it goes
// along the dock's edge on side. A side of a group in the center area
// (Options.Documents) splits the area. next may be in a floating window:
// the panel then moves into that window. It reports whether the panel
// moved: not when the layout would go over the Options' limits. With
// Options.Link it also brings here a panel that a linked Dock holds: one
// of this Dock's own, or one of theirs this Dock can take (see Link).
func (d *Dock) Move(id, next string, side Side) bool {
	if d.panels[id] == nil {
		return d.moveAcross(id, next, side)
	}
	d.touched()
	d.syncSizes()
	if !d.m.move(id, next, side) {
		return false
	}
	d.activate(id)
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

// touched forgets what the last SetLayout could not find: once the Dock
// has changed since, it is not applied again.
func (d *Dock) touched() { d.wanted, d.absent = nil, nil }

// changed tells the app the user changed the layout.
func (d *Dock) changed() {
	d.touched()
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
		if len(sp.kids) != sp.p.Len() || slices.ContainsFunc(sp.kids, func(k *node) bool {
			return k.parent == nil || k.parent != sp.kids[0].parent
		}) {
			continue // the model changed since, and has the sizes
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

// keptFocus is the focus of a window before a rebuild: the dock's, or
// a floating one's.
type keptFocus struct {
	r         *widget.Root
	focus     widget.Widget
	headerOf  string // the panel whose group's header, strip tab or flyout's header had it, or ""
	contentOf string // the panel whose content had it, or ""
	inCenter  bool   // Options.Center had it
	frameOf   string // the panel naming the frame inside the window that it was in, or ""
}

// keepFocus records the focus of the window with Root r.
func (d *Dock) keepFocus(r *widget.Root) keptFocus {
	k := keptFocus{r: r}
	if r != nil && r.Focus() != nil {
		k.focus = r.Focus()
		k.inCenter = d.opt.Center != nil && isIn(k.focus, d.opt.Center)
		for _, p := range d.order {
			if p.Content != nil && isIn(k.focus, p.Content) {
				k.contentOf = p.ID
				break
			}
		}
		if g := d.focusedGroup(r); g != nil {
			k.headerOf = g.n.sel
		} else if t, ok := k.focus.(*stripTab); ok && t.s.d == d {
			k.headerOf = t.id
		} else if f := d.fly; f != nil && isIn(k.focus, f) && k.contentOf != f.id {
			k.headerOf = f.id
		}
		if fr := d.frameOf(k.focus); fr != nil {
			k.frameOf = fr.fv.f.title()
		}
	}
	return k
}

// restoreFocus puts a window's focus back after a rebuild took it: on a
// widget that is in the window's new tree too (a panel's content, the
// center), or on the header of the group that now holds the panel whose
// header had it, or on the strip tab of the panel that is auto-hidden now
// and whose content or header had it. With documents, one on a content or placeholder that
// another panel now covers goes to that group's header. The focus of a
// frame that is gone (on its title bar, say) goes to the header of the
// panel that named it, or when that closed to the first area, so that the
// keyboard still reaches the dock.
func (d *Dock) restoreFocus(k keptFocus) {
	r := k.r
	if r == nil || k.focus == nil || r.Focus() != nil {
		return
	}
	if k.headerOf != "" {
		if d.focusStripTab(r, k.headerOf) {
			return
		}
		if g := d.groups[d.m.group(k.headerOf)]; g != nil && g.Root() == r {
			r.SetFocus(g.tabs)
			return
		}
	}
	if k.focus.WidgetBase().Root() == r {
		treehook.Focus(r, k.focus) // a view the user scrolled stays put
		return
	}
	if k.contentOf != "" && d.focusStripTab(r, k.contentOf) {
		return
	}
	if d.opt.Documents {
		n := d.m.group(k.contentOf)
		if k.inCenter {
			n = d.m.centerLeaf()
		}
		if g := d.groups[n]; g != nil && g.Root() == r {
			r.SetFocus(g.tabs)
			return
		}
	}
	if k.frameOf == "" {
		return
	}
	if g := d.groups[d.m.group(k.frameOf)]; g != nil && g.Root() == r {
		r.SetFocus(g.tabs)
	} else if as := d.areas(d.roots()); r == d.Root() && len(as) > 0 {
		r.SetFocus(as[0].to)
	}
}

// rebuild makes the widgets for the model's trees again: Panes for the
// splits, a groupView for each group, and the center. What did not move
// in the model does not leave the widget tree (unmoved).
func (d *Dock) rebuild() { d.rebuildTree(false) }

// rebuildTree is rebuild; away also puts the flyout away.
func (d *Dock) rebuildTree(away bool) {
	kept := []keptFocus{d.keepFocus(d.Root())}
	for _, fv := range d.floats {
		if fv.root != nil {
			kept = append(kept, d.keepFocus(fv.root))
		}
	}
	defer func() {
		for _, k := range kept {
			d.restoreFocus(k)
		}
	}()
	d.dockNoFloat()
	if f := d.fly; f != nil && (away || !d.m.hidden(f.id) || d.m.group(f.id).edge != f.side) {
		d.dropFlyout() // put away, pinned, closed or on another strip
	}
	ws, was := d.unmoved()
	old := d.groups
	treehook.Move(ws, func() {
		d.groups = map[*node]*groupView{}
		d.splits = map[*node]*splitView{}
		d.was = was
		d.tree = d.build(d.m.root)
		d.buildStrips()
		d.setChildren()
		d.Relayout()
		d.syncFloats()
	})
	d.was = nil
	for n, g := range old {
		if d.groups[n] != g {
			g.SetChildren() // its content is no longer its child
		}
	}
	d.park()
	if d.link != nil {
		// A panel another Dock has taken, and rebuilt with first, may
		// have left this one's tree only now.
		for _, o := range d.link.docks {
			if o != d {
				o.park()
			}
		}
	}
}

// unmoved returns the widgets a rebuild can move without disturbing
// them: the group views whose tabs are as they were, the contents shown
// in a group that shows them still, and the center. It returns the group
// views too, by group.
func (d *Dock) unmoved() (ws []any, was map[*node]*groupView) {
	was = map[*node]*groupView{}
	for n, g := range d.groups {
		if g.Root() != d.rootOf(n) {
			continue // it moved to another window
		}
		if p := d.panels[g.shown]; p != nil && g.body != nil && p.Content == g.body &&
			n.sel == g.shown && d.m.group(g.shown) == n && !n.hid(g.shown) {
			ws = append(ws, g.body)
		}
		if ids := n.pinned(); slices.Equal(ids, g.ids) && len(ids) > 0 && d.m.group(ids[0]) == n {
			was[n] = g
			ws = append(ws, g)
		}
	}
	if c := d.placeholder(); c != nil && c.WidgetBase().Root() != nil {
		ws = append(ws, c)
	}
	return ws, was
}

// setChildren puts the docked tree in the Dock, above it the floating
// panels drawn inside the window in their stacking order, then the
// flyout, which the user asked for last, the strips it slides out from
// under, and on top the drop indicator.
func (d *Dock) setChildren() {
	var kids []widget.Widget
	if d.tree != nil {
		kids = append(kids, d.tree)
	}
	for _, f := range d.m.floats {
		if fv := d.floats[f]; fv != nil && fv.frame != nil {
			kids = append(kids, fv.frame)
		}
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
			was += k.share()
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
		if n.center && len(n.panels) == 0 {
			return d.placeholder()
		}
		if len(n.pinned()) == 0 {
			return nil
		}
		g := d.was[n]
		if g != nil {
			g.update()
		} else {
			g = newGroupView(d, n)
		}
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

// rootOf is the Root of the window that shows group n: a floating
// window's, else the Dock's.
func (d *Dock) rootOf(n *node) *widget.Root {
	if f := d.m.floatOf(n); f != nil {
		if fv := d.floats[f]; fv != nil && fv.frame == nil {
			return fv.root
		}
	}
	return d.Root()
}

// Measure takes the room it is given (widget.Widget).
func (d *Dock) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: c.MaxW, H: c.MaxH})
}

// Arrange gives the strips their sides, the tree the room between them,
// the flyout its part of that, the floating panels inside the window
// their places in it and the drop indicator the whole dock
// (widget.Widget).
func (d *Dock) Arrange() {
	b := d.Bounds()
	content := d.contentRect()
	if d.tree != nil {
		d.tree.WidgetBase().SetRect(content)
	}
	for _, k := range d.Children() {
		if fr, ok := k.(*floatFrame); ok {
			fr.SetRect(d.frameRect(fr.fv.f))
		}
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
func (d *Dock) Paint(*widget.Painter) {
	if len(d.floats) > 0 {
		d.watchFocus()
	}
}

// Event handles F6, Shift+F6 and the group menu keys (widget.Widget).
func (d *Dock) Event(e widget.Event) bool {
	k, ok := e.(*widget.KeyEvent)
	if !ok || !k.Pressed {
		return false
	}
	mods := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch {
	case k.Key == window.KeyF6 && (mods == 0 || mods == window.ModShift):
		return d.cycleFocus(d.Root(), d.roots(), mods == window.ModShift)
	case k.Key == window.KeyTab && (mods == 0 || mods == window.ModShift):
		return d.tabFocus(mods == window.ModShift)
	case k.Key == window.KeyMenu && mods == 0, k.Key == window.KeyF10 && mods == window.ModShift:
		if g := d.focusedGroup(d.Root()); g != nil {
			g.openMenu()
			return true
		}
	}
	return false
}

// area is a stop of F6: the widget the focus is in when it is in the
// area, and the one F6 focuses.
type area struct{ in, to widget.Widget }

// roots returns the trees shown in the Dock's own window: the docked one,
// and those of the floating panels drawn inside it, oldest first.
func (d *Dock) roots() []*node {
	var in []*floatWin
	for _, f := range d.m.floats {
		if fv := d.floats[f]; fv != nil && fv.frame != nil {
			in = append(in, f)
		}
	}
	slices.SortFunc(in, func(a, b *floatWin) int { return a.seq - b.seq })
	out := []*node{d.m.root}
	for _, f := range in {
		out = append(out, f.root)
	}
	return out
}

// areas returns the stops of F6 under roots: each group (its tab bar
// takes the focus), and the center when it can take the focus, in tree
// order. Around the docked tree go the auto-hide strips, the start's
// before it and the end's and the bottom's after.
func (d *Dock) areas(roots []*node) []area {
	var out []area
	strip := func(root *node, ss ...*strip) {
		for _, s := range ss {
			if root == d.m.root && s != nil {
				out = append(out, area{s, s.tabs[0]})
			}
		}
	}
	each := func(n *node) bool {
		switch {
		case !n.leaf():
		case n.center && len(n.panels) == 0:
			if c := d.opt.Center; c != nil && firstFocusable(c) != nil {
				out = append(out, area{c, firstFocusable(c)})
			}
		default:
			if g := d.groups[n]; g != nil {
				out = append(out, area{g, g.tabs})
			}
		}
		return true
	}
	for _, root := range roots {
		strip(root, d.strips[0])
		walk(root, each)
		strip(root, d.strips[1:]...)
	}
	return out
}

// cycleFocus moves the focus of window r to the next (or previous) area
// under roots.
func (d *Dock) cycleFocus(r *widget.Root, roots []*node, back bool) bool {
	as := d.areas(roots)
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

// focusedGroup returns the group whose header holds the focus of window
// r, or nil.
func (d *Dock) focusedGroup(r *widget.Root) *groupView {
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
	if d.panels[id] != p {
		return // OnClose removed it
	}
	if d.isDoc(p) {
		d.removeByUser(p)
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
	if as := d.areas(d.roots()); len(as) > 0 {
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

// moveToEdge moves panel id to side, from the group menu: in a floating
// window that holds other panels too, along that window's edge; else
// along the dock's edge (which docks a floating panel).
func (d *Dock) moveToEdge(id string, side Side) {
	p := d.panels[id]
	if p == nil {
		return
	}
	d.userMove(func() bool {
		if !d.m.drop([]string{id}, id, d.edgeTarget(id, side)) {
			return false
		}
		d.activate(id)
		return true
	}, fmt.Sprintf(d.str("%s moved to %s"), p.Title, sideName(side)))
}

// edgeTarget is where moveToEdge moves panel id.
func (d *Dock) edgeTarget(id string, side Side) target {
	if f := d.m.floatOf(d.m.group(id)); f != nil && len(panelsIn(f.root)) > 1 {
		return target{float: f, side: side}
	}
	return target{side: side}
}

// windowItem returns the group menu's item that moves panel id into
// another floating window, as a tab: the way there without dragging.
func (d *Dock) windowItem(id string) []*widget.MenuItem {
	if !d.canFloat([]string{id}) {
		return nil
	}
	own := d.m.floatOf(d.m.group(id))
	var sub []*widget.MenuItem
	for _, f := range d.m.floats {
		if f == own {
			continue
		}
		to := f.title()
		p := d.panels[to]
		if p == nil {
			continue
		}
		sub = append(sub, &widget.MenuItem{Label: p.Title, Action: func() { d.moveToWindow(id, to) }})
	}
	if len(sub) == 0 {
		return nil
	}
	return []*widget.MenuItem{{Label: d.str("Move to Window"), Submenu: sub}}
}

// moveToWindow moves panel id into panel next's group, from the group
// menu.
func (d *Dock) moveToWindow(id, next string) {
	p := d.panels[id]
	if p == nil {
		return
	}
	d.userMove(func() bool {
		if !d.m.move(id, next, Tab) {
			return false
		}
		d.activate(id)
		return true
	}, fmt.Sprintf(d.str("%s moved"), p.Title))
}
