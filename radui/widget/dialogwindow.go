package widget

import (
	"errors"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Dialogs in windows of their own (ShowDialogWindow, Root.DialogWindows).
//
// A dialog window has a child Root of its own, made with the owner
// Root's settings and driven by it: the owner forwards the events of
// the dialog's window (Step), frames it from its own Step(nil), and
// copies its theme, Strings, locale, UI scale and direction to it each
// frame. The child Root is in no App's list and no rootSet; Run and
// RunApp route a window no Root owns to the Root of its Owner chain.
// The window is owned by the owner's window and modal to it (package
// window holds the owner's input back). A Root without a window is the
// exception (dialogroot.go).

// ErrNoDialogWindow is ShowDialogWindow's error when the Root's host
// cannot open dialog windows: it is not a *window.Window.
var ErrNoDialogWindow = errors.New("widget: dialog windows need a window.Window host")

// dialogWinHost is what a dialog's window must offer; *window.Window has it.
type dialogWinHost interface {
	Host
	SetSize(width, height int) error
	SetMinSize(width, height int) error
	Close()
	Closed() bool
}

// dialogWinFactory opens a modal window owned by owner (the owner
// Root's host), width by height logical units of the owner's host,
// titled title, as a sheet where sheet is set and the platform has
// them.
type dialogWinFactory func(owner Host, title string, width, height int, sheet bool) (dialogWinHost, error)

func windowDialogs(owner Host, title string, width, height int, sheet bool) (dialogWinHost, error) {
	if h, ok := owner.(*noWindowHost); ok {
		return h.openDialog(title, width, height) // dialogroot.go
	}
	ow, ok := owner.(*window.Window)
	if !ok {
		return nil, ErrNoDialogWindow
	}
	w, err := ow.App().NewWindow(window.Options{Title: title, Width: width, Height: height, Owner: ow, Modal: true, Sheet: sheet})
	if err != nil {
		return nil, err
	}
	return w, nil
}

// dialogRoot is the state of a Root that shows a dialog in a window of
// its own: the owner Root, the dialog, the owner's locale last copied,
// and the window's minimum height last set (growDialogWindow).
type dialogRoot struct {
	owner  *Root
	d      *Dialog
	locale *locale.Tag
	minH   int
	// from is the owner's layers that the dialog was opened from.
	from []*Layer
}

// Window returns the dialog's own window while it shows in one
// (ShowDialogWindow), else nil.
func (d *Dialog) Window() *window.Window {
	if d.child == nil {
		return nil
	}
	return d.child.Window()
}

// showingIn reports whether d shows in r, as a layer or in a window r
// owns.
func (d *Dialog) showingIn(r *Root) bool {
	if d.child != nil {
		return d.child.dlg.owner == r
	}
	o := d.Root()
	return d.layer != nil && o == r && o.hasLayer(d.layer)
}

// ShowDialogWindow shows d in a window of its own, owned by r's window
// and modal to it (no owner and not modal for a Root without a window,
// see NewDialogRoot), sized to d's content (at least 320 logical pixels
// wide, at most the owner's monitor work area), titled with d's title.
// The user can resize the window, but not below the height d's content
// needs (up to the work area's). When the content grows (a Prompt
// showing a validation message), the window grows with it, again up to
// the work area's height; the body of a dialog taller than that scrolls,
// as in a dialog that is taller than r's window (see Dialog).
// d gets its own Root, driven by r's Step, with r's theme, locale,
// Strings, UI scale and direction; r's window gets no input until d
// closes. Escape and the window's close button run OnCancel (a close
// request with no OnCancel is refused). It focuses d's first focusable
// widget, as ShowDialog does.
//
// It returns ErrNoDialogWindow when r's host is not a *window.Window,
// and window.NewWindow's error when the window cannot open; then
// nothing is shown, and the caller may call ShowDialog instead.
// Showing a dialog that is already showing in r (in a window or a
// layer) does nothing; one showing in another Root is closed there
// first. Call it on the UI goroutine.
//
// With DialogSheets on, the window is a sheet on macOS: it has no title
// bar, cannot be moved or resized by the user (it still grows with its
// content), and a second dialog of r waits until the first closes.
//
// Dialog windows were tried by hand on Windows 11 and macOS only; see
// "Dialog windows" in the package doc.
func (r *Root) ShowDialogWindow(d *Dialog) error {
	if d.showingIn(r) {
		return nil
	}
	if r.newDialogHost == nil {
		return ErrNoDialogWindow
	}
	if ow, ok := r.host.(*window.Window); ok && !ow.Visible() {
		// Known before the dialog is attached (which may start work)
		// to a Root that would not live on.
		return window.ErrBadOwner
	}
	d.Close() // showing elsewhere
	if r.windowless() {
		r.syncFollow() // no Frame may have run yet
	}
	// As Push for a modal layer.
	r.closeMenus(func(*Layer) bool { return true })
	r.dismissUnderModal()
	// The dialog's Root is made first, on a host that draws nothing, so
	// the dialog is measured where it will live and the window opens at
	// its size. Work that attaching would start (a wizard page's) waits
	// for the window (sizing, startPending).
	c := NewRoot(sizingHost{}, r.theme)
	c.FollowSystem, c.following = false, false // the owner's theme rules
	c.dlg = &dialogRoot{owner: r, d: d, from: r.actingIn}
	c.NativePopups, c.DialogWindows, c.newDialogHost = r.NativePopups, r.DialogWindows, r.newDialogHost
	c.DialogSheets, c.canSheet = r.DialogSheets, r.canSheet
	c.newToolHost = r.newToolHost
	c.syncDialogRoot()
	d.inWindow = true
	c.SetContent(d)
	w, h := r.dialogWindowSize(d)
	host, err := r.newDialogHost(r.host, d.title, w, h, r.DialogSheets)
	if err != nil {
		c.SetContent(nil)
		d.inWindow = false
		c.cancelTasks()
		r.retiring = append(r.retiring, c)
		return err
	}
	c.postMu.Lock() // Post reads the host from other goroutines
	c.host = host
	waiting := len(c.posted) > 0
	c.postMu.Unlock()
	if waiting { // posted on the sizing host, which woke nothing
		c.Post(func() {})
	}
	if _, ok := host.(*window.Window); ok {
		c.newPopup = windowPopups
	}
	c.seedDeskScale()
	startPending(d)
	c.needLayout, c.dirty = true, true
	c.damageAll()
	c.OnKey = func(e *KeyEvent) bool {
		if e.Pressed && e.Key == window.KeyEscape && c.keyLayer() == nil {
			d.cancel()
			return true
		}
		return false
	}
	c.OnClose = func() bool {
		d.cancel()
		return false // OnCancel closes it, through Close
	}
	d.child = c
	r.dialogRoots = append(r.dialogRoots, c)
	c.syncDialogRoot() // joins r's Access
	c.setFocus(nil)
	c.moveFocus(false)
	if c.focus == nil && d.Default != nil {
		c.SetFocus(d.Default)
	}
	return nil
}

// sizing reports whether r only measures a dialog before its window
// opens (ShowDialogWindow). Work waits for the window then, so that
// nothing runs when it cannot open.
func (r *Root) sizing() bool {
	_, ok := r.host.(sizingHost)
	return ok
}

// startPending starts what waited in w's subtree while it was measured
// (sizing): a wizard page's Work.
func startPending(w Widget) {
	if wz, ok := w.(*Wizard); ok {
		wz.attachHook()
	}
	for _, c := range w.WidgetBase().children {
		startPending(c)
	}
}

// cancel runs OnCancel, the dialog's Escape and close button.
func (d *Dialog) cancel() {
	if d.OnCancel != nil {
		d.OnCancel()
	}
}

// closeWindow closes the window d shows in and lets go of its Root.
// With keep (Dialog.Close), the dialogs shown over d move to the Root
// that showed d, as dialog layers stay when one beneath them closes: a
// button's fn may show one and return true (AddButton). Without it (the
// owner closing) they close with d.
func (d *Dialog) closeWindow(keep bool) {
	c := d.child
	if c == nil {
		return
	}
	var over []shownOver
	if keep {
		over = c.takeShownOver()
	}
	d.child, d.inWindow = nil, false
	c.closeDialogRoots()
	if o := c.dlg.owner; o != nil {
		o.dialogRoots = slices.DeleteFunc(o.dialogRoots, func(x *Root) bool { return x == c })
	}
	c.SetContent(nil)
	if !c.hostClosed() {
		if h, ok := c.host.(interface{ Close() }); ok {
			h.Close()
		}
	}
	if c.acc != nil {
		c.acc.remove(c)
	}
	c.cancelTasks()
	if o := c.dlg.owner; o != nil {
		// Retired at the owner's next Step(nil), not inside the handler
		// that closed the dialog: posted functions and commits run
		// after handlers, as always.
		o.retiring = append(o.retiring, c)
		o.showAgain(over)
	}
}

// shownOver is a dialog that showed over another one, and those that
// showed over it.
type shownOver struct {
	d    *Dialog
	win  bool // in a window
	over []shownOver
}

// takeShownOver closes the dialogs shown over c's dialog (its dialog
// layers, and its dialog windows with what shows over them) and returns
// them, oldest first, for showAgain.
func (c *Root) takeShownOver() []shownOver {
	var out []shownOver
	for _, l := range slices.Clone(c.layers) {
		if d, ok := l.Widget.(*Dialog); ok && d.layer == l {
			d.Close()
			out = append(out, shownOver{d: d})
		}
	}
	for _, x := range slices.Clone(c.dialogRoots) {
		d := x.dlg.d
		if d.child != x {
			continue
		}
		over := x.takeShownOver()
		d.closeWindow(false)
		out = append(out, shownOver{d: d, win: true, over: over})
	}
	return out
}

// showAgain shows the dialogs of list in r, as they showed before
// (window or layer) where it can, and what showed over each over it.
func (r *Root) showAgain(list []shownOver) {
	for _, s := range list {
		if !s.win || r.ShowDialogWindow(s.d) != nil {
			r.ShowDialog(s.d)
		}
		to := r
		if s.d.child != nil {
			to = s.d.child
		}
		to.showAgain(s.over)
	}
}

// retireDialogs lets go of the closed dialogs' Roots that no Step will
// drive again: what was posted to them runs now and, posted later (a
// cancelled task's OnDone), when the loop wakes for them (retire,
// retiredWake), as for a closed window's Root.
func (r *Root) retireDialogs() {
	for len(r.retiring) > 0 {
		c := r.retiring[0]
		r.retiring = r.retiring[1:]
		c.retire()
		c.frameClosed()
		r.retiring = append(r.retiring, c.retiring...) // its own dialogs'
		c.retiring = nil
	}
}

// closeDialogRoots closes the dialog windows r owns, newest first,
// without OnCancel, and its tool windows, as its window closes.
func (r *Root) closeDialogRoots() {
	r.closeToolRoots() // and its tool windows (toolwindow.go)
	for len(r.dialogRoots) > 0 {
		c := r.dialogRoots[len(r.dialogRoots)-1]
		if c.dlg.d.child == c {
			c.dlg.d.closeWindow(false)
		} else {
			r.dialogRoots = r.dialogRoots[:len(r.dialogRoots)-1]
		}
	}
}

// dialogWindowSize returns the size of a window for d in the logical
// units of r's host: d's natural size at r's UI scale, at least 320 by
// d's height and at most the owner's monitor work area.
func (r *Root) dialogWindowSize(d *Dialog) (w, h int) {
	maxW, maxH := workArea(r.host)
	z := r.zoom()
	s := d.Measure(Constraints{MaxW: maxW / z, MaxH: maxH / z})
	return int(math.Ceil(min(s.W*z, maxW))), int(math.Ceil(min(s.H*z, maxH)))
}

// monitorHost is a host that knows which monitor it is on;
// *window.Window is one.
type monitorHost interface {
	Monitor() (window.Monitor, bool)
}

// workArea returns the size of the work area of the monitor that the
// first of hosts that knows is on, or 4096 by 4096.
func workArea(hosts ...Host) (w, h float64) {
	for _, h := range hosts {
		if mh, ok := h.(monitorHost); ok {
			if m, ok := mh.Monitor(); ok && m.WorkArea.W > 0 && m.WorkArea.H > 0 {
				return m.WorkArea.W, m.WorkArea.H
			}
		}
	}
	return 4096, 4096
}

// sizingHost is the host of a dialog's Root until its window opens: it
// draws nothing.
type sizingHost struct{}

// Size is the size of the host (Host): 1 by 1.
func (sizingHost) Size() (w, h int) { return 1, 1 }

// Scale is the host's scale (Host): 1.
func (sizingHost) Scale() float64 { return 1 }

// Framebuffer returns an empty surface (Host).
func (sizingHost) Framebuffer() *gfx.Surface { return gfx.NewSurface(0, 0) }

// Present does nothing (Host).
func (sizingHost) Present() error { return nil }

// FramePending is always true, so nothing is drawn (Host).
func (sizingHost) FramePending() bool { return true }

// SetCursor does nothing (Host).
func (sizingHost) SetCursor(window.Cursor) {}

// syncDialogRoot copies the owner's theme, Strings, locale, UI scale and
// direction to a dialog's Root.
func (c *Root) syncDialogRoot() {
	o := c.dlg.owner
	if c.theme != o.theme {
		c.SetTheme(o.theme)
	}
	if c.strings != o.strings {
		c.strings, c.strTab = o.strings, nil
		c.notifyStrings()
	}
	if o.localeSet && c.dlg.locale != o.locale {
		c.dlg.locale = o.locale
		c.SetLocale(*o.locale)
	}
	if z := o.zoom(); c.UIScale() != z { // the desktop's text size included
		c.SetUIScale(z)
	}
	if c.acc != o.acc && !c.hostClosed() && c.dlg.d.child == c { // its window is open
		if c.acc != nil {
			c.acc.remove(c)
		}
		if o.acc != nil {
			o.acc.Add(c)
		}
	}
	if c.dir != o.dir {
		c.SetDirection(o.dir)
	}
}

// stepDialogRoots frames the dialog windows r owns, after r's own
// frame: it copies r's settings to them, lets go of those whose window
// closed some other way (with its owner, or by Window().Close), and
// grows a window whose dialog no longer fits.
func (r *Root) stepDialogRoots() error {
	defer r.retireDialogs()
	for _, c := range slices.Clone(r.dialogRoots) {
		d := c.dlg.d
		if c.hostClosed() {
			if d.child == c {
				lost := r.windowless() && c.ownerClosed()
				d.closeWindow(false)
				if lost {
					r.cancelUnshown(d)
				}
			}
			continue
		}
		c.syncDialogRoot()
		c.growDialogWindow()
		if err := c.Step(nil); err != nil {
			return err
		}
	}
	return nil
}

// growDialogWindow keeps the window's minimum height at the height the
// dialog's content needs, capped at the work area's height, and asks
// for a taller window once when the content no longer fits (a Prompt
// showing a validation message). It asks only when that height
// changes, so a window manager that clamps the size is not asked again
// each frame, and the window manager keeps the user's resizes above
// the minimum. It never shrinks the window.
func (c *Root) growDialogWindow() {
	h, ok := c.host.(dialogWinHost)
	if !ok || c.content == nil {
		return
	}
	hw, hh := h.Size()
	_, maxH := workArea(c.host, c.dlg.owner.host) // the dialog may have moved to another monitor
	z := c.zoom()
	s := c.content.Measure(Constraints{MaxW: float64(hw) / z, MaxH: maxH / z})
	need := max(1, int(math.Ceil(min(s.H*z, maxH))))
	if need == c.dlg.minH {
		return
	}
	c.dlg.minH = need
	_ = h.SetMinSize(min(int(math.Ceil(dialogMinW*z)), hw), need)
	if need > hh {
		_ = h.SetSize(hw, need)
	}
}

// dialogMinW is the narrowest a dialog window can be resized to, in
// the dialog's logical pixels (times its UI scale for the window), as
// Dialog.Measure's minimum width; a narrower window keeps its width.
const dialogMinW = 320

// dialogRootFor returns the dialog or tool window Root among r's whose
// window is t's top-level window or owns it, or nil.
func (r *Root) dialogRootFor(t *window.Window) *Root {
	if len(r.dialogRoots) == 0 && len(r.toolRoots) == 0 {
		return nil
	}
	for o := t.Toplevel(); o != nil; o = o.Owner() {
		for _, c := range r.ownedRoots() {
			if cw, ok := c.host.(*window.Window); ok && cw == o {
				return c
			}
		}
	}
	return nil
}

// drivesDialogWindow reports whether t is the window of one of r's
// dialog or tool window Roots, nested ones included.
func (r *Root) drivesDialogWindow(t *window.Window) bool {
	for _, c := range r.ownedRoots() {
		if cw, ok := c.host.(*window.Window); ok && cw == t || c.drivesDialogWindow(t) {
			return true
		}
	}
	return false
}

// dialogDeadline returns the soonest Deadline of r's dialog Roots, or
// -1.
func (r *Root) dialogDeadline() time.Duration {
	d := time.Duration(-1)
	for _, c := range r.dialogRoots {
		if x := c.Deadline(); x >= 0 && (d < 0 || x < d) {
			d = x
		}
	}
	return d
}

// stateHost is a host that knows its window state; *window.Window is
// one.
type stateHost interface {
	State() window.WindowState
}

// wantsDialogWindow reports whether ShowDialog should try a window:
// DialogWindows is on, the host can open one, and its window is not
// fullscreen (a child window over a fullscreen space is unreliable on
// macOS, and covers the owner elsewhere). A macOS sheet belongs to a
// fullscreen window as to any other (DialogSheets).
func (r *Root) wantsDialogWindow() bool {
	if !r.DialogWindows || r.newDialogHost == nil {
		return false
	}
	if r.DialogSheets && r.canSheet {
		return true
	}
	w, ok := r.host.(stateHost)
	return !ok || !w.State().Fullscreen
}

// stepDialogEvent hands an accessibility event that is not r's to its
// dialog Roots, which have windows of their own in r's Access. Other
// events about no window are not: the owner's settings reach them
// through syncDialogRoot.
func (r *Root) stepDialogEvent(ev window.Event) {
	for _, c := range slices.Clone(r.ownedRoots()) {
		c.Step(ev)
	}
}

// dialogRootOf returns the Root of one of r's dialog or tool windows
// (or of theirs) that w belongs to, or nil: SetFocus on r with a widget
// of a dialog shown in a window focuses it there, as it would in a
// layer.
func (r *Root) dialogRootOf(w Widget) *Root {
	if w == nil || len(r.dialogRoots) == 0 && len(r.toolRoots) == 0 {
		return nil
	}
	wr := w.WidgetBase().root
	for c := wr; c != nil; c = c.ownerRoot() {
		if c.ownerRoot() == r {
			return wr
		}
	}
	return nil
}

// ownerRoot returns the Root that drives r's dialog or tool window, or
// nil.
func (r *Root) ownerRoot() *Root {
	switch {
	case r.dlg != nil:
		return r.dlg.owner
	case r.tool != nil:
		return r.tool.owner
	}
	return nil
}
