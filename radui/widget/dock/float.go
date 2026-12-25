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
// floatView. Where the host cannot open windows and FloatWindowsOrInside
// is set, the view is a frame inside the Dock (inside.go); else it is a
// tool window (widget.Root.OpenToolWindow) owned by the dock's window.
// Both show a floatBox holding the window's tree of groupViews and
// splits. rebuild makes those again with the docked
// ones (syncFloats), closes the windows of floats the model no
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
	tree  widget.Widget // the built widgets of f.root
	box   *floatBox
	root  *widget.Root // the tool window's Root; nil while not open
	owner *widget.Root // the Root that opened it
	frame *floatFrame  // the frame inside the window, instead of a window
}

// win returns fv's window, or nil (not open, or a test's host).
func (fv *floatView) win() *window.Window {
	if fv.root == nil {
		return nil
	}
	return fv.root.Window()
}

// open reports whether fv's window is open, or its frame shown.
func (fv *floatView) open() bool {
	if fv.frame != nil {
		return true
	}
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

// setTitle names the window after the panel last put or selected there.
func (fv *floatView) setTitle(d *Dock) {
	if fv.frame != nil {
		fv.frame.retitle()
	}
	if w := fv.win(); w != nil && !w.Closed() {
		if p := d.panels[fv.f.title()]; p != nil {
			w.SetTitle(p.Title)
		}
	}
}

// close records the window's placement and closes it. The tree goes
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
	fv.root, fv.frame = nil, nil // the frame leaves at setChildren
	fv.newBox(fv.box.d)
}

// newBox puts the window's tree into a new floatBox.
func (fv *floatView) newBox(d *Dock) {
	fv.box = newFloatBox(d, fv)
	if fv.tree != nil {
		fv.box.setTree(fv.tree)
	}
}

// syncFloats shows the model's floats after a rebuild: a tree of
// groupViews for each, windows closed for floats the model no longer has, and the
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
		fv.tree = d.build(f.root)
		fv.box.setTree(fv.tree)
		if fv.frame != nil {
			fv.frame.setBox(fv.box)
		}
		fv.setTitle(d)
	}
	d.openFloats()
}

// openFloats opens the window of each float that has none. A float
// whose window cannot open is docked, unless the dock's window is
// hidden or the Dock in no Root: then it waits for the next layout.
func (d *Dock) openFloats() {
	defer d.park() // a panel's window may have changed
	d.pending = false
	r := d.Root()
	if d.insideHost(r) {
		d.openInside()
		return
	}
	if r != nil {
		d.dropFrames()
	}
	var failed []*floatWin
	for _, f := range d.m.floats {
		fv := d.floats[f]
		if fv == nil || fv.open() {
			continue
		}
		if fv.root != nil { // closed with the dock's window
			fv.root = nil
			fv.newBox(d)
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
		for _, id := range panelsIn(f.root) {
			if !d.m.redock(id) {
				d.m.close(id) // no room for it docked
			}
		}
	}
	d.rebuild()
}

// dropFrames takes away the frames of floating panels drawn inside the
// window, once the Dock is in a Root that opens windows.
func (d *Dock) dropFrames() {
	dropped := false
	for _, fv := range d.floats {
		if fv.frame != nil {
			fv.frame, dropped = nil, true
			fv.newBox(d)
		}
	}
	if dropped {
		d.setChildren()
	}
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
// may name them (FloatNone already docks every float).
func (d *Dock) dockNoFloat() {
	for _, f := range slices.Clone(d.m.floats) {
		for _, id := range panelsIn(f.root) {
			if p := d.panels[id]; p != nil && p.NoFloat && !d.m.redock(id) {
				d.m.close(id) // no room for it docked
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
	d.park()
}

// Detached closes the floating windows once the Dock has left its Root
// for good: not when it only moved within the tree and is back by the
// next frame (widget.Detacher). Layout still has them; they open again
// when the Dock is shown again.
func (d *Dock) Detached() {
	d.unparkAll() // Attached parks again if the Dock only moved
	old := d.home
	if old == nil {
		return
	}
	gone := func() {
		if d.Root() == old {
			return
		}
		d.conceal(false) // the focus left with the Dock
		for _, fv := range d.floats {
			if fv.root != nil && fv.owner == old {
				fv.close()
				d.pending = true
			}
		}
		if d.link != nil && d.Root() == nil && !windowShut(old) { // a closed window: AfterClose
			if d.unwatch != nil {
				d.unwatch()
			}
			d.watched, d.unwatch = nil, nil
			d.windowClosed()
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
	if p := d.panels[fv.f.title()]; p != nil {
		o.Title = p.Title
	}
	if s.Width > 0 && s.Height > 0 && s.Width <= widget.MaxSavedWindowSide && s.Height <= widget.MaxSavedWindowSide {
		o.Width, o.Height = s.Width, s.Height
	}
	if s.Positioned && inPos(s.X) && inPos(s.Y) && len(s.Monitor) <= widget.MaxSavedMonitorName && d.monitorThere(s.Monitor) {
		o.ScreenX, o.ScreenY, o.Positioned = s.X, s.Y, true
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
// window's panels as their close buttons do (OnClose may refuse), and
// docks the ones that cannot close.
func (d *Dock) closeFloat(fv *floatView) {
	for _, id := range panelsIn(fv.f.root) {
		if d.m.floatOf(d.m.group(id)) != fv.f {
			continue
		}
		if p := d.panels[id]; p != nil && p.NoClose {
			d.redockByUser(id)
			continue
		}
		d.closeByUser(id)
	}
}

// canFloat reports whether panels ids of d may float.
func (d *Dock) canFloat(ids []string) bool { return d.floatable(d, ids) }

// floatable reports whether panels ids of src, d or a Dock linked with
// it, may join a float of d.
func (d *Dock) floatable(src *Dock, ids []string) bool {
	if d.opt.Floating == FloatNone || len(ids) == 0 {
		return false
	}
	for _, id := range ids {
		if p := src.panels[id]; p == nil || p.NoFloat {
			return false
		}
	}
	return true
}

// Float moves panel id into a floating window of its own, beside the
// place it had, and reports whether it floats. A panel that shares a
// floating window with others moves out of it into its own. Where the
// host cannot open windows, FloatWindowsOrInside floats it inside the
// dock's window instead. It returns false for an unknown or closed
// panel, with FloatNone or Panel.NoFloat, when the Dock is in no Root,
// when there are Options.MaxFloats windows already, and when the window
// cannot open: the dock's host is not a window.Window (without
// FloatWindowsOrInside), or its window is hidden. A panel that already
// floats alone stays as it is (true).
func (d *Dock) Float(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.Float(id) }); ok {
		return done
	}
	d.touched()
	return d.floatPanels([]string{id}, id, nil)
}

// Floating reports whether panel id is in a floating window.
func (d *Dock) Floating(id string) bool {
	if o := d.lentTo(id); o != nil {
		return o.Floating(id)
	}
	return d.m.floatOf(d.m.group(id)) != nil
}

// Redock docks floating panel id where it was before it floated, or at
// the dock's End, and reports whether it was floating.
func (d *Dock) Redock(id string) bool {
	if done, ok := d.follow(id, func(o *Dock) bool { return o.Redock(id) }); ok {
		return done
	}
	d.touched()
	d.syncSizes()
	if !d.redock(id) {
		return false
	}
	d.activate(id)
	d.rebuild()
	return true
}

// redock docks panel id in the model, keeping its window's placement
// for when it floats again.
func (d *Dock) redock(id string) bool {
	g := d.m.group(id)
	f := d.m.floatOf(g)
	if f == nil {
		return false
	}
	if fv := d.floats[f]; fv != nil {
		fv.record()
	}
	d.noteFloat(id)
	return d.m.redock(id)
}

// noteFloat keeps the window of panel id, if it floats alone, for when it
// floats again.
func (d *Dock) noteFloat(id string) {
	if g := d.m.group(id); d.alone(g, []string{id}) {
		f := d.m.floatOf(g)
		d.lastWin[id] = f.win
		if f.inside.Width > 0 {
			d.lastInside[id] = f.inside
		}
	}
}

// redockByUser docks panel id from its menu or the float's close
// button.
func (d *Dock) redockByUser(id string) {
	title := ""
	if p := d.panels[id]; p != nil {
		title = p.Title
	}
	d.userMove(func() bool {
		if !d.redock(id) {
			return false
		}
		d.activate(id)
		return true
	}, fmt.Sprintf(d.str("%s docked"), title))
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
	if d.alone(g, ids) {
		return true // floats alone already
	}
	if w := r.Window(); w != nil && !w.Visible() {
		return false
	}
	d.syncSizes()
	old := d.m.save()
	var inside FloatRect
	if d.insideHost(r) {
		inside = d.newInside(ids, g)
	}
	f := d.m.float(ids, sel, d.newFloatWin(ids, g, p))
	if f == nil {
		return false // one more would be over the limits
	}
	f.inside = inside
	d.trying = f
	d.rebuild()
	d.trying = nil
	if fv := d.floats[f]; fv != nil && fv.open() {
		d.activate(sel)
		return true
	}
	d.m.load(old) // back where they were
	d.rebuild()
	return false
}

// alone reports whether panels ids are all that a floating window
// holds, in one group g.
func (d *Dock) alone(g *node, ids []string) bool {
	return g != nil && g.parent == nil && len(g.panels) == len(ids) && d.m.floatOf(g) != nil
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
	gv := d.shownView(ids, g)
	if s.Width == 0 && gv != nil && gv.WidgetBase().Root() != nil {
		z := gv.WidgetBase().Root().UIScale()
		r := gv.WidgetBase().WindowRect()
		s.Width, s.Height = int(math.Round(r.W*z)), int(math.Round(r.H*z))
		if s.Width < paneMin || s.Height < paneMin {
			s.Width, s.Height = 0, 0
		}
		if w := gv.WidgetBase().Root().Window(); w != nil && p == nil {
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

// shownView returns the widget that shows panels ids, in group g: the
// flyout of an auto-hidden panel that is out, else the group's view, or
// nil.
func (d *Dock) shownView(ids []string, g *node) widget.Widget {
	if d.fly != nil && len(ids) == 1 && d.fly.id == ids[0] {
		return d.fly
	}
	if v := d.groups[g]; v != nil {
		return v
	}
	return nil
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
	if !d.canFloat([]string{id}) || !d.m.floatFits([]string{id}) {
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
		if d.alone(d.m.group(ids[0]), ids) {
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
	if ids = d.present(ids); len(ids) > 0 {
		d.floatByUser(ids, sel, p)
	}
}

// floatBox is a floating window's content: its groups and splits, and
// a drop target for the dock's panels.
type floatBox struct {
	widget.Base
	d    *Dock
	fv   *floatView
	tree widget.Widget
	ind  *indicator
}

func newFloatBox(d *Dock, fv *floatView) *floatBox {
	return &floatBox{d: d, fv: fv, ind: &indicator{}}
}

// setTree shows tree, under the drop indicator. rebuild keeps the
// focus.
func (b *floatBox) setTree(tree widget.Widget) {
	b.tree = tree
	b.SetChildren(tree, b.ind)
	b.Relayout()
}

// Measure is the tree's size (widget.Widget).
func (b *floatBox) Measure(c widget.Constraints) widget.Size {
	if b.tree == nil {
		return c.Clamp(widget.Size{})
	}
	return widget.MeasureChild(b.tree, c)
}

// Arrange gives the tree and the indicator the whole window, and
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

// Event handles F6, Shift+F6 and the group menu keys in the floating
// window, as the Dock does in its own; inside the window the Dock does
// (widget.Widget).
func (b *floatBox) Event(e widget.Event) bool {
	k, ok := e.(*widget.KeyEvent)
	if !ok || !k.Pressed || b.fv.frame != nil {
		return false
	}
	r := b.Root()
	if r == nil {
		return false
	}
	mods := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch {
	case k.Key == window.KeyF6 && (mods == 0 || mods == window.ModShift):
		return b.d.cycleFocus(r, []*node{b.fv.f.root}, mods == window.ModShift)
	case k.Key == window.KeyMenu && mods == 0, k.Key == window.KeyF10 && mods == window.ModShift:
		if g := b.d.focusedGroup(r); g != nil {
			g.openMenu()
			return true
		}
	}
	return false
}

// surface returns the box as a place to drop panels on.
func (b *floatBox) surface() surface {
	return surface{d: b.d, w: b, root: b.fv.f.root, float: b.fv.f}
}

// drop returns where a drop at pos (the box's coordinates) puts the
// panels of dr, and which it moves; ok is false for a drag the float does
// not take.
func (b *floatBox) drop(dr *widget.Drag, pos gfx.Point) (z zone, it *dragItems, ids []string, ok bool) {
	it, ok = dr.Items.(*dragItems)
	if !ok || b.d.floats[b.fv.f] != b.fv {
		return zone{}, nil, nil, false
	}
	ids = b.d.takes(it)
	if !b.d.floatable(it.d, ids) {
		return zone{}, nil, nil, false
	}
	z, ok = b.surface().zoneAt(pos, ids)
	return z, it, ids, ok && b.d.canDrop(it.d, ids, it.sel, z.t)
}

// DragOver shows where a drag of the dock's panels would go in the
// floating window (widget.DragTarget).
func (b *floatBox) DragOver(dr *widget.Drag, pos gfx.Point) window.DragAction {
	z, _, _, ok := b.drop(dr, pos)
	if !ok {
		b.ind.set(gfx.Rect{})
		return window.DragNone
	}
	b.ind.set(z.rect)
	return window.DragMove
}

// DragLeave hides the indicator (widget.DragTarget).
func (b *floatBox) DragLeave(*widget.Drag) { b.ind.set(gfx.Rect{}) }

// DragDrop moves the dragged panels where DragOver showed
// (widget.DragTarget).
func (b *floatBox) DragDrop(dr *widget.Drag, pos gfx.Point, _ window.DragAction) {
	b.ind.set(gfx.Rect{})
	z, it, ids, ok := b.drop(dr, pos)
	if !ok {
		return
	}
	b.d.dropped(it, ids, z)
	b.d.raise(b.fv.f)
}
