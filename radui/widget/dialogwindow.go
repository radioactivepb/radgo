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
// window holds the owner's input back).

// ErrNoDialogWindow is ShowDialogWindow's error when the Root's host
// cannot open dialog windows: it is not a *window.Window.
var ErrNoDialogWindow = errors.New("widget: dialog windows need a window.Window host")

// dialogWinHost is what a dialog's window must offer; *window.Window has it.
type dialogWinHost interface {
	Host
	SetSize(width, height int) error
	Close()
	Closed() bool
}

// dialogWinFactory opens a modal window owned by owner (the owner
// Root's host), width by height logical units of the owner's host,
// titled title.
type dialogWinFactory func(owner Host, title string, width, height int) (dialogWinHost, error)

func windowDialogs(owner Host, title string, width, height int) (dialogWinHost, error) {
	ow, ok := owner.(*window.Window)
	if !ok {
		return nil, ErrNoDialogWindow
	}
	w, err := ow.App().NewWindow(window.Options{Title: title, Width: width, Height: height, Owner: ow, Modal: true})
	if err != nil {
		return nil, err
	}
	return w, nil
}

// dialogRoot is the state of a Root that shows a dialog in a window of
// its own: the owner Root, the dialog, and the owner's locale last
// copied.
type dialogRoot struct {
	owner  *Root
	d      *Dialog
	locale *locale.Tag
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
// and modal to it, sized to d's content (at least 320 logical pixels
// wide, at most the owner's monitor work area), titled with d's title.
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
// Experimental: dialog windows are new in 0.3 and untested on real
// desktops; see "Dialog windows" in the package doc.
func (r *Root) ShowDialogWindow(d *Dialog) error {
	if d.showingIn(r) {
		return nil
	}
	if r.newDialogHost == nil {
		return ErrNoDialogWindow
	}
	w, h := r.dialogWindowSize(d)
	host, err := r.newDialogHost(r.host, d.title, w, h)
	if err != nil {
		return err
	}
	d.Close() // showing elsewhere
	c := NewRoot(host, r.theme)
	c.FollowSystem, c.following = false, false // the owner's theme rules
	c.dlg = &dialogRoot{owner: r, d: d}
	c.NativePopups, c.DialogWindows, c.newDialogHost = r.NativePopups, r.DialogWindows, r.newDialogHost
	c.syncDialogRoot()
	c.OnKey = func(e *KeyEvent) bool {
		if e.Pressed && e.Key == window.KeyEscape && len(c.layers) == 0 {
			d.cancel()
			return true
		}
		return false
	}
	c.OnClose = func() bool {
		d.cancel()
		return false // OnCancel closes it, through Close
	}
	d.child, d.inWindow = c, true
	c.SetContent(d)
	r.dialogRoots = append(r.dialogRoots, c)
	if r.acc != nil {
		r.acc.Add(c)
	}
	c.setFocus(nil)
	c.moveFocus(false)
	if c.focus == nil && d.Default != nil {
		c.SetFocus(d.Default)
	}
	return nil
}

// cancel runs OnCancel, the dialog's Escape and close button.
func (d *Dialog) cancel() {
	if d.OnCancel != nil {
		d.OnCancel()
	}
}

// closeWindow closes the window d shows in and lets go of its Root.
func (d *Dialog) closeWindow() {
	c := d.child
	if c == nil {
		return
	}
	d.child, d.inWindow = nil, false
	c.closeDialogRoots()
	if o := c.dlg.owner; o != nil {
		o.dialogRoots = slices.DeleteFunc(o.dialogRoots, func(x *Root) bool { return x == c })
	}
	c.SetContent(nil)
	c.cancelTasks()
	if !c.hostClosed() {
		if h, ok := c.host.(interface{ Close() }); ok {
			h.Close()
		}
	}
	if c.acc != nil {
		c.acc.remove(c)
	}
}

// closeDialogRoots closes the dialog windows r owns, newest first,
// without OnCancel, as its window closes.
func (r *Root) closeDialogRoots() {
	for len(r.dialogRoots) > 0 {
		c := r.dialogRoots[len(r.dialogRoots)-1]
		if c.dlg.d.child == c {
			c.dlg.d.closeWindow()
		} else {
			r.dialogRoots = r.dialogRoots[:len(r.dialogRoots)-1]
		}
	}
}

// dialogWindowSize returns the size of a window for d in the logical
// units of r's host: d's natural size at r's UI scale, at least 320 by
// d's height and at most the owner's monitor work area.
func (r *Root) dialogWindowSize(d *Dialog) (w, h int) {
	maxW, maxH := 4096.0, 4096.0
	if ow, ok := r.host.(*window.Window); ok {
		if m, ok := ow.Monitor(); ok && m.WorkArea.W > 0 && m.WorkArea.H > 0 {
			maxW, maxH = m.WorkArea.W, m.WorkArea.H
		}
	}
	z := r.zoom()
	s := d.naturalSize(r, maxW/z, maxH/z)
	return int(math.Ceil(min(s.W*z, maxW))), int(math.Ceil(min(s.H*z, maxH)))
}

// naturalSize measures d as it shows in a window, at most maxW by maxH
// Root logical pixels, with r's theme and Strings. A dialog that shows
// already is measured where it is; one that does not is measured in a
// Root of its own on a host that draws nothing.
func (d *Dialog) naturalSize(r *Root, maxW, maxH float64) Size {
	was := d.inWindow
	d.inWindow = true
	defer func() { d.inWindow = was }()
	c := Constraints{MaxW: maxW, MaxH: maxH}
	if d.Root() != nil {
		return d.Measure(c)
	}
	m := NewRoot(sizingHost{}, r.theme)
	m.FollowSystem, m.following = false, false
	m.dlg = &dialogRoot{owner: r, d: d}
	m.syncDialogRoot()
	m.SetContent(d)
	s := d.Measure(c)
	m.SetContent(nil)
	return s
}

// sizingHost is the host of the Root that measures a dialog before its
// window opens: it draws nothing.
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
	if c.UIScale() != o.UIScale() {
		c.SetUIScale(o.UIScale())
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
	for _, c := range slices.Clone(r.dialogRoots) {
		d := c.dlg.d
		if c.hostClosed() {
			if d.child == c {
				d.closeWindow()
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

// growDialogWindow asks for a taller window when the dialog's content
// no longer fits its height (a Prompt showing a validation message). It
// never shrinks the window.
func (c *Root) growDialogWindow() {
	h, ok := c.host.(dialogWinHost)
	if !ok || c.content == nil {
		return
	}
	hw, hh := h.Size()
	z := c.zoom()
	s := c.content.Measure(Constraints{MaxW: float64(hw) / z, MaxH: 4096})
	if need := int(math.Ceil(s.H * z)); need > hh {
		_ = h.SetSize(hw, need)
	}
}

// dialogRootFor returns the dialog Root among r's whose window is t's
// top-level window or owns it, or nil.
func (r *Root) dialogRootFor(t *window.Window) *Root {
	if len(r.dialogRoots) == 0 {
		return nil
	}
	for o := t.Toplevel(); o != nil; o = o.Owner() {
		for _, c := range r.dialogRoots {
			if cw, ok := c.host.(*window.Window); ok && cw == o {
				return c
			}
		}
	}
	return nil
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

// wantsDialogWindow reports whether ShowDialog should try a window:
// DialogWindows is on, the host can open one, and its window is not
// fullscreen (a child window over a fullscreen space is unreliable on
// macOS, and covers the owner elsewhere).
func (r *Root) wantsDialogWindow() bool {
	if !r.DialogWindows || r.newDialogHost == nil {
		return false
	}
	if w, ok := r.host.(*window.Window); ok && w.State().Fullscreen {
		return false
	}
	return true
}

// stepDialogEvent hands an accessibility event that is not r's to its
// dialog Roots, which have windows of their own in r's Access. Other
// events about no window are not: the owner's settings reach them
// through syncDialogRoot.
func (r *Root) stepDialogEvent(ev window.Event) {
	for _, c := range slices.Clone(r.dialogRoots) {
		c.Step(ev)
	}
}
