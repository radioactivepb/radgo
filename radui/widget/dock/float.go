package dock

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Floating panels. Each floating window of the model (floatWin) has a
// floatView: a tool window (widget.Root.OpenToolWindow) owned by the
// dock's window, whose content is a floatBox holding the group's
// groupView. rebuild makes the groupViews of the floats again with the
// docked ones (syncFloats), closes the windows of floats the model no
// longer has, and opens the missing ones (openFloats). A float that
// cannot open is docked again, except while the dock's window is hidden
// or the Dock is in no Root: then it waits (pending) and opens when the
// Dock is next laid out.

// openTool opens a tool window showing content, owned by r's window;
// tests replace it.
var openTool = func(r *widget.Root, content widget.Widget, o *widget.ToolWindowOptions) (*widget.Root, error) {
	return r.OpenToolWindow(content, o)
}

// floatView is a floating window as shown.
type floatView struct {
	f     *floatWin
	g     *groupView
	box   *floatBox
	root  *widget.Root // the tool window's Root; nil while not open
	owner *widget.Root // the Root that opened it
}

// win returns fv's window, or nil (not open, or a test's host).
func (fv *floatView) win() *window.Window {
	if fv.root == nil {
		return nil
	}
	return fv.root.Window()
}

// open reports whether fv's window is open.
func (fv *floatView) open() bool {
	if fv.root == nil {
		return false
	}
	w := fv.win()
	return w == nil || !w.Closed()
}

// record reads the window's size, position and monitor into the model,
// so Layout has them even after the window closed. A size is read only
// while the window is normal (not maximized, fullscreen or minimized).
func (fv *floatView) record() {
	w := fv.win()
	if w == nil || w.Closed() {
		return
	}
	s := fv.f.win
	if w.State() == (window.WindowState{}) {
		s.Width, s.Height = w.Size()
		if x, y, ok := w.ScreenPosition(); ok {
			s.Positioned, s.X, s.Y = true, x, y
			s.Monitor = ""
			if m, ok := w.Monitor(); ok && len(m.Name) <= widget.MaxSavedMonitorName {
				s.Monitor = m.Name
			}
		}
	}
	fv.f.win = s
}

// setTitle names the window after the group's selected panel.
func (fv *floatView) setTitle(d *Dock) {
	if w := fv.win(); w != nil && !w.Closed() {
		if p := d.panels[fv.f.group.sel]; p != nil {
			w.SetTitle(p.Title)
		}
	}
}

// close records the window's placement and closes it. The group goes
// into a new box, as the old one leaves the closed window's Root only
// at its owner's next step, and a window opened before that could not
// take it.
func (fv *floatView) close() {
	fv.record()
	if w := fv.win(); w != nil {
		w.Close()
	} else if fv.root != nil {
		fv.root.SetContent(nil)
	}
	fv.root = nil
	if fv.g != nil {
		fv.box = newFloatBox(fv.box.d, fv)
		fv.box.setGroup(fv.g)
	}
}

// syncFloats shows the model's floats after a rebuild: a groupView for
// each, windows closed for floats the model no longer has, and the
// missing windows opened.
func (d *Dock) syncFloats() {
	for f, fv := range d.floats {
		if !slices.Contains(d.m.floats, f) {
			fv.close()
			delete(d.floats, f)
		}
	}
	for _, f := range d.m.floats {
		fv := d.floats[f]
		if fv == nil {
			fv = &floatView{f: f}
			fv.box = newFloatBox(d, fv)
			d.floats[f] = fv
		}
		fv.g = newGroupView(d, f.group)
		d.groups[f.group] = fv.g
		fv.box.setGroup(fv.g)
		fv.setTitle(d)
	}
	d.openFloats()
}

// openFloats opens the window of each float that has none. A float
// whose window cannot open is docked, unless the dock's window is
// hidden or the Dock in no Root: then it waits for the next layout.
func (d *Dock) openFloats() {
	d.pending = false
	r := d.Root()
	var failed []*floatWin
	for _, f := range d.m.floats {
		fv := d.floats[f]
		if fv == nil || fv.open() {
			continue
		}
		if fv.root != nil { // closed with the dock's window
			fv.root = nil
			fv.box = newFloatBox(d, fv)
			fv.box.setGroup(fv.g)
		}
		if r == nil || d.gone {
			d.pending = true
			continue
		}
		root, err := openTool(r, fv.box, d.toolOptions(fv))
		switch {
		case err == nil:
			fv.root, fv.owner = root, r
			fv.setTitle(d)
		case errors.Is(err, window.ErrBadOwner):
			d.pending = true
		case f == d.trying: // floatPanels undoes it
		default:
			failed = append(failed, f)
		}
	}
	if !d.pending {
		d.retry = 0
	} else if r != nil {
		// The dock's window is hidden: try again later, less often the
		// longer it stays hidden.
		d.retry = min(max(2*d.retry, retryMin), retryMax)
		d.retryFloats(d.retry)
	}
	if len(failed) == 0 {
		return
	}
	for _, f := range failed {
		for _, id := range slices.Clone(f.group.panels) {
			d.m.redock(id)
		}
	}
	d.rebuild()
}

const (
	retryMin = 250 * time.Millisecond
	retryMax = 4 * time.Second
)

// retryFloats runs openFloats after wait (on the next frame for 0)
// while a float waits for its window. One run waits at a time: a run on
// the next frame replaces a later one, and a run on another Root (the
// Dock moved) replaces one on the old Root, which may never come.
func (d *Dock) retryFloats(wait time.Duration) {
	r := d.Root()
	if !d.pending || r == nil {
		return
	}
	if d.retryCancel != nil {
		if d.retryRoot == r && (wait > 0 || d.retryNow) {
			return
		}
		d.retryCancel()
	}
	d.retryGen++
	gen := d.retryGen
	run := func() {
		if d.retryGen != gen {
			return
		}
		d.retryCancel = nil
		if d.pending {
			d.openFloats()
		}
	}
	d.retryRoot, d.retryNow = r, wait <= 0
	if wait <= 0 {
		r.Post(run)
		d.retryCancel = func() {}
	} else {
		d.retryCancel = r.After(wait, run)
	}
}

// dockNoFloat docks the floating panels that may not float: a Layout
// may name them (Options.NoFloat already docks every float).
func (d *Dock) dockNoFloat() {
	for _, f := range slices.Clone(d.m.floats) {
		for _, id := range slices.Clone(f.group.panels) {
			if p := d.panels[id]; p != nil && p.NoFloat {
				d.m.redock(id)
			}
		}
	}
}

// Attached opens the floating windows on the Dock's new Root, closing
// those still open on another one (widget.Attacher).
func (d *Dock) Attached() {
	r := d.Root()
	d.home = r
	d.linkAttached(r)
	for _, fv := range d.floats {
		if fv.root != nil && fv.owner != r {
			fv.close()
		}
	}
	if len(d.floats) > 0 {
		d.pending = true
		d.retryFloats(0)
	}
}

// Detached closes the floating windows once the Dock has left its Root
// for good: not when it only moved within the tree and is back by the
// next frame (widget.Detacher). Layout still has them; they open again
// when the Dock is shown again.
func (d *Dock) Detached() {
	old := d.home
	if old == nil {
		return
	}
	gone := func() {
		if d.Root() == old {
			return
		}
		for _, fv := range d.floats {
			if fv.root != nil && fv.owner == old {
				fv.close()
				d.pending = true
			}
		}
	}
	if w := old.Window(); w != nil && w.Closed() {
		gone() // its floats closed with it; no step of it is coming
		return
	}
	old.Post(gone)
}

// toolOptions returns the options of fv's window: its saved size, and
// its saved position when that is in range and its monitor is still
// there (as widget.SavedWindow's placement rule).
func (d *Dock) toolOptions(fv *floatView) *widget.ToolWindowOptions {
	s := fv.f.win
	o := &widget.ToolWindowOptions{OnClose: func() { d.closeFloat(fv) }}
	if p := d.panels[fv.f.group.sel]; p != nil {
		o.Title = p.Title
	}
	if s.Width > 0 && s.Height > 0 && s.Width <= widget.MaxSavedWindowSide && s.Height <= widget.MaxSavedWindowSide {
		o.Width, o.Height = s.Width, s.Height
	}
	if s.Positioned && inPos(s.X) && inPos(s.Y) && len(s.Monitor) <= widget.MaxSavedMonitorName && d.monitorThere(s.Monitor) {
		o.X, o.Y, o.Positioned = s.X, s.Y, true
	}
	return o
}

// inPos reports whether v is a usable saved window coordinate.
func inPos(v int) bool {
	return v >= -widget.MaxSavedWindowPos && v <= widget.MaxSavedWindowPos
}

// monitorThere reports whether a monitor named name is connected, or
// name is empty, or the monitors are unknown.
func (d *Dock) monitorThere(name string) bool {
	r := d.Root()
	if name == "" || r == nil || r.Window() == nil {
		return true
	}
	ms, err := r.Window().App().Monitors()
	if err != nil || len(ms) == 0 {
		return true
	}
	return slices.ContainsFunc(ms, func(m window.Monitor) bool { return m.Name == name })
}

// closeFloat is a floating window's close button: it closes the
// group's panels as their close buttons do (OnClose may refuse), and
// docks the ones that cannot close.
func (d *Dock) closeFloat(fv *floatView) {
	for _, id := range slices.Clone(fv.f.group.panels) {
		g := d.m.group(id)
		if g == nil || g.float != fv.f {
			continue
		}
		if p := d.panels[id]; p != nil && p.NoClose {
			d.redockByUser(id)
			continue
		}
		d.closeByUser(id)
	}
}

// floatable reports whether the panels of a drag may join a float of d.
func (d *Dock) floatable(it *dragItems) bool {
	if d.opt.NoFloat {
		return false
	}
	for _, id := range it.ids {
		if p := it.d.panels[id]; p == nil || p.NoFloat {
			return false
		}
	}
	return true
}

// canFloat reports whether panels ids may float.
func (d *Dock) canFloat(ids []string) bool {
	if d.opt.NoFloat || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if p := d.panels[id]; p == nil || p.NoFloat {
			return false
		}
	}
	return true
}

// Float moves panel id into a floating window of its own, beside the
// place it had, and reports whether it floats. It returns false for an
// unknown or closed panel, with Options.NoFloat or Panel.NoFloat, when
// the Dock is in no Root, and when the window cannot open: the dock's
// host is not a window.Window, or its window is hidden. A panel that
// already floats alone stays as it is (true).
func (d *Dock) Float(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.Float(id) }); ok {
		return done
	}
	d.wanted = nil
	return d.floatPanels([]string{id}, id, nil)
}

// Floating reports whether panel id is in a floating window.
func (d *Dock) Floating(id string) bool {
	if o := d.lentTo(id); o != nil {
		return o.Floating(id)
	}
	g := d.m.group(id)
	return g != nil && g.float != nil
}

// Redock docks floating panel id where it was before it floated, or at
// the dock's End, and reports whether it was floating.
func (d *Dock) Redock(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.Redock(id) }); ok {
		return done
	}
	d.wanted = nil
	d.syncSizes()
	if !d.redock(id) {
		return false
	}
	d.rebuild()
	return true
}

// redock docks panel id in the model, keeping its window's placement
// for when it floats again.
func (d *Dock) redock(id string) bool {
	g := d.m.group(id)
	if g == nil || g.float == nil {
		return false
	}
	if fv := d.floats[g.float]; fv != nil {
		fv.record()
	}
	if len(g.panels) == 1 {
		d.lastWin[id] = g.float.win
	}
	return d.m.redock(id)
}

// redockByUser docks panel id from its menu or the float's close
// button.
func (d *Dock) redockByUser(id string) {
	title := ""
	if p := d.panels[id]; p != nil {
		title = p.Title
	}
	d.userMove(func() bool { return d.redock(id) }, fmt.Sprintf(d.str("%s docked"), title))
}

// at is a point on the desktop, in window.Window.ScreenPosition's
// coordinates.
type at struct{ x, y int }

// floatPanels floats panels ids in a new window, selecting sel, with
// its top left near p (nil: beside their place in the dock), and
// reports whether they float.
func (d *Dock) floatPanels(ids []string, sel string, p *at) bool {
	r := d.Root()
	if !d.canFloat(ids) || r == nil {
		return false
	}
	g := d.m.group(ids[0])
	if g == nil {
		return false
	}
	for _, id := range ids[1:] {
		if d.m.group(id) != g {
			return false
		}
	}
	if g.float != nil && len(g.panels) == len(ids) {
		return true // floats alone already
	}
	if w := r.Window(); w != nil && !w.Visible() {
		return false
	}
	d.syncSizes()
	prevSel, at := g.sel, indexOf(g.panels, ids[0])
	f := d.m.float(ids, sel, d.newFloatWin(ids, g, p))
	d.trying = f
	d.rebuild()
	d.trying = nil
	if fv := d.floats[f]; fv != nil && fv.root != nil {
		return true
	}
	// Undo: back into the group they left when it is still there (a
	// float they were torn from), else docked where they were.
	if len(g.panels) > 0 && d.m.group(g.panels[0]) == g {
		d.m.drop(ids, sel, target{group: g, side: Tab, index: min(at, len(g.panels))})
	} else {
		for _, id := range ids {
			d.m.redock(id)
		}
	}
	if ng := d.m.group(prevSel); ng != nil && contains1(ng.panels, ids[0]) {
		ng.sel = prevSel
	}
	d.rebuild()
	return false
}

// newFloatWin returns the placement of a new floating window of panels
// ids, now in group g: its last window for one panel that floated
// before, else g's size, at p or over g's place in the dock.
func (d *Dock) newFloatWin(ids []string, g *node, p *at) widget.SavedWindow {
	var s widget.SavedWindow
	if len(ids) == 1 {
		if w, ok := d.lastWin[ids[0]]; ok {
			s = w
		}
	}
	gv := d.groups[g]
	if s.Width == 0 && gv != nil && gv.Root() != nil {
		z := gv.Root().UIScale()
		r := gv.WindowRect()
		s.Width, s.Height = int(math.Round(r.W*z)), int(math.Round(r.H*z))
		if s.Width < paneMin || s.Height < paneMin {
			s.Width, s.Height = 0, 0
		}
		if w := gv.Root().Window(); w != nil && p == nil {
			if x, y, ok := w.ScreenPosition(); ok {
				s.Positioned, s.X, s.Y, s.Monitor = true, x+int(r.X*z)+floatOffset, y+int(r.Y*z)+floatOffset, ""
			}
		}
	}
	if p != nil {
		// The tab under the pointer, as near as the frame allows.
		s.Positioned, s.X, s.Y, s.Monitor = inPos(p.x) && inPos(p.y), p.x-floatGrab, p.y-floatGrab/2, ""
	}
	return s
}

const (
	// floatOffset moves a new float off its group's place, so the
	// window does not look like the group itself.
	floatOffset = 32
	// floatGrab is how far left of (and half as far above) the drop
	// point a window floated by a drag opens.
	floatGrab = 40
)

// floatItem returns the group menu's Float or Dock item for panel id.
func (d *Dock) floatItem(id string) []*widget.MenuItem {
	if d.Floating(id) {
		return []*widget.MenuItem{{Label: d.str("Dock"), Action: func() { d.redockByUser(id) }}}
	}
	if !d.canFloat([]string{id}) {
		return nil
	}
	return []*widget.MenuItem{{Label: d.str("Float"), Action: func() { d.floatByUser([]string{id}, id, nil) }}}
}

// floatByUser floats panels from a menu or a drag, telling the app.
func (d *Dock) floatByUser(ids []string, sel string, p *at) {
	title := ""
	if pn := d.panels[sel]; pn != nil {
		title = pn.Title
	}
	d.userMove(func() bool {
		if g := d.m.group(ids[0]); g != nil && g.float != nil && len(g.panels) == len(ids) {
			return false
		}
		return d.floatPanels(ids, sel, p)
	}, fmt.Sprintf(d.str("%s floated"), title))
}

// dragEnded handles the end of a drag of panels: a drop outside every
// window floats them there.
func (d *Dock) dragEnded(dr *widget.Drag, it *dragItems) {
	if it.d != d || !dr.DroppedOutside() {
		return
	}
	x, y, ok := dr.DropPoint()
	d.droppedOutside(it.ids, it.sel, x, y, ok)
}

// droppedOutside floats panels ids dropped outside every window at
// x, y when ok.
func (d *Dock) droppedOutside(ids []string, sel string, x, y int, ok bool) {
	var p *at
	if ok {
		p = &at{x, y}
	}
	d.floatByUser(ids, sel, p)
}

// floatBox is a floating window's content: the group, and a drop
// target that adds dragged panels of the dock as tabs.
type floatBox struct {
	widget.Base
	d   *Dock
	fv  *floatView
	g   *groupView
	ind *indicator
	at  int // the tab gap DragOver showed
}

func newFloatBox(d *Dock, fv *floatView) *floatBox {
	return &floatBox{d: d, fv: fv, ind: &indicator{}}
}

// setGroup shows g, keeping the focus as rebuild does.
func (b *floatBox) setGroup(g *groupView) {
	r := b.Root()
	var focus widget.Widget
	inTabs := false
	if r != nil {
		focus = r.Focus()
		inTabs = focus != nil && b.g != nil && isIn(focus, b.g.tabs)
	}
	b.g = g
	b.SetChildren(g, b.ind)
	b.Relayout()
	if r == nil || focus == nil || r.Focus() != nil {
		return
	}
	switch {
	case inTabs:
		r.SetFocus(g.tabs)
	case focus.WidgetBase().Root() == r:
		r.SetFocus(focus)
	}
}

// Measure is the group's size (widget.Widget).
func (b *floatBox) Measure(c widget.Constraints) widget.Size {
	if b.g == nil {
		return c.Clamp(widget.Size{})
	}
	return widget.MeasureChild(b.g, c)
}

// Arrange gives the group and the indicator the whole window, and
// records the window's placement (widget.Widget).
func (b *floatBox) Arrange() {
	r := b.Bounds()
	for _, k := range b.Children() {
		k.WidgetBase().SetRect(gfx.Rect{W: r.W, H: r.H})
	}
	if b.fv.box == b {
		b.fv.record()
	}
}

// Paint draws nothing of its own (widget.Widget).
func (b *floatBox) Paint(*widget.Painter) {}

// Event opens the group menu on the Menu key or Shift+F10 while the
// tab bar has the focus (widget.Widget).
func (b *floatBox) Event(e widget.Event) bool {
	k, ok := e.(*widget.KeyEvent)
	if !ok || !k.Pressed || b.g == nil {
		return false
	}
	mods := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	if k.Key == window.KeyMenu && mods == 0 || k.Key == window.KeyF10 && mods == window.ModShift {
		if r := b.Root(); r != nil && isIn(r.Focus(), b.g.tabs) {
			b.g.openMenu()
			return true
		}
	}
	return false
}

// drop returns the tab gap a drop at pos (the box's coordinates) adds
// the panels at, and the indicator's rectangle; ok is false for a drag
// the float does not take.
func (b *floatBox) drop(dr *widget.Drag, pos gfx.Point) (i int, r gfx.Rect, ok bool) {
	it, ok := dr.Items.(*dragItems)
	if !ok || b.g == nil || !b.d.takes(it) || !b.d.floatable(it) || b.d.floats[b.fv.f] != b.fv {
		return 0, gfx.Rect{}, false
	}
	g := b.g
	h := g.header()
	if pos.Y >= h {
		bb := b.Bounds()
		return len(g.n.panels), gfx.Rect{W: bb.W, H: bb.H}, true
	}
	tr := g.tabs.WindowRect()
	br := b.WindowRect()
	i = g.gapAt(pos.X - (tr.X - br.X))
	x := tr.X - br.X + g.gapX(i)
	return i, gfx.Rect{X: x - 2, Y: tr.Y - br.Y, W: 4, H: max(tr.H, h)}, true
}

// DragOver shows where a drag of the dock's panels would go: a tab of
// the float (widget.DragTarget).
func (b *floatBox) DragOver(dr *widget.Drag, pos gfx.Point) window.DragAction {
	i, r, ok := b.drop(dr, pos)
	if !ok {
		b.ind.set(gfx.Rect{})
		return window.DragNone
	}
	b.at = i
	b.ind.set(r)
	return window.DragMove
}

// DragLeave hides the indicator (widget.DragTarget).
func (b *floatBox) DragLeave(*widget.Drag) { b.ind.set(gfx.Rect{}) }

// DragDrop adds the dragged panels to the float as tabs
// (widget.DragTarget).
func (b *floatBox) DragDrop(dr *widget.Drag, pos gfx.Point, _ window.DragAction) {
	b.ind.set(gfx.Rect{})
	i, _, ok := b.drop(dr, pos)
	if !ok {
		return
	}
	it := dr.Items.(*dragItems)
	d, n := b.d, b.fv.f.group
	title := ""
	if p := it.d.panels[it.sel]; p != nil {
		title = p.Title
	}
	msg := fmt.Sprintf(d.str("%s moved"), title)
	t := target{group: n, side: Tab, index: i}
	if it.d != d {
		d.userBring(it.d, it.ids, it.sel, t, d, msg)
		return
	}
	d.userMove(func() bool { return d.m.drop(it.ids, it.sel, t) }, msg)
}
