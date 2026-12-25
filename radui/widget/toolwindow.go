package widget

import (
	"errors"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radui/window"
)

// Tool windows (Root.OpenToolWindow): floating panels and palettes.
//
// A tool window's Root is made and driven as a dialog window's is
// (dialogwindow.go): it is in no App's list, the owner Root forwards
// the events of its window (Step), frames it from its own Step(nil) and
// copies its theme, Strings, locale, UI scale and direction to it each
// frame. Unlike a dialog it is not modal: the owner keeps its input,
// and key presses the tool window's widgets leave unused go on to the
// owner's menu shortcuts and Actions (Root.key, ownerKey). The window is
// a window.Options.ToolWindow owned by the owner's window.

// ErrNoToolWindow is OpenToolWindow's error when the Root's host cannot
// open tool windows: it is not a *window.Window.
//
// Experimental: new in 0.3.
var ErrNoToolWindow = errors.New("widget: tool windows need a window.Window host")

// ToolWindowOptions are the settings of Root.OpenToolWindow. The zero
// value opens an untitled window at its content's natural size, placed
// by the desktop.
//
// Experimental: new in 0.3.
type ToolWindowOptions struct {
	// Title is the window's title.
	Title string
	// Width and Height are the content size in logical pixels of the
	// owner's window; zero means the content's natural size, at most
	// the owner's monitor work area.
	Width, Height int
	// X and Y, with Positioned, are the frame's top left on the desktop
	// (window.Options.ScreenX and ScreenY); ignored on Wayland.
	X, Y       int
	Positioned bool
	// OnClose is called when the user presses the window's close
	// button. Nil closes the window; with OnClose set the window stays
	// open unless OnClose closes it (Root.Window().Close()).
	OnClose func()
}

// errContentShown is OpenToolWindow's error for content that is still
// in a widget tree.
var errContentShown = errors.New("widget: tool window content is shown elsewhere")

// toolWinFactory opens a tool window owned by owner (the owner Root's
// host) with o; tests replace it.
type toolWinFactory func(owner Host, o window.Options) (Host, error)

func windowTools(owner Host, o window.Options) (Host, error) {
	ow, ok := owner.(*window.Window)
	if !ok {
		return nil, ErrNoToolWindow
	}
	o.Owner, o.ToolWindow = ow, true
	w, err := ow.App().NewWindow(o)
	if err != nil {
		return nil, err
	}
	return w, nil
}

// toolRoot is the state of a tool window's Root: its owner and the
// owner's locale last copied.
type toolRoot struct {
	owner  *Root
	locale *locale.Tag
	// held is set while the window waits for a modal dialog
	// (toolBlocked), and focus holds the widgets that had the focus
	// then, in its Root and in the Roots of its own dialog and tool
	// windows.
	held  bool
	focus map[*Root]Widget
}

// OpenToolWindow shows content in a tool window owned by r's window
// (window.Options Owner and ToolWindow) and returns the window's Root.
// That Root is driven by r's Step, as a dialog window's is: it takes r's
// theme, Strings, locale, UI scale and direction each frame, joins r's
// Access as a window of its own, and is in no App's Roots. Key presses
// its widgets leave unused go on to r's menu shortcuts and Actions, so
// the app's shortcuts work while the tool window has the focus. While r
// shows a modal dialog the tool window takes no input, as r's own window
// does not: input under way ends (a held press is cancelled, the focus
// leaves and comes back after). Work
// started with its Go runs on r, as for a dialog window.
//
// The window opens opaque, also when r's window is translucent
// (window.Options.Translucent), and so do dialog windows and the floats of
// package dock. If the theme's Window colour is see-through, call
// Window().SetTranslucent(true) on the new Root.
//
// Close it with Window().Close(); it also closes with r's window. Once
// closed, its content is taken out of it (SetContent(nil)), so the
// widget can be shown again elsewhere; content that OnClose already
// put elsewhere stays there. It returns ErrNoToolWindow when
// r's host is not a *window.Window, and window.NewWindow's error (such
// as window.ErrBadOwner for a hidden window) when the window cannot
// open; then content is not attached anywhere. content must not be in
// a widget tree (a Root, or another widget's children): take it out
// first, or OpenToolWindow returns an error and opens nothing. Call it
// on the UI goroutine.
//
// Experimental: new in 0.3.
func (r *Root) OpenToolWindow(content Widget, o *ToolWindowOptions) (*Root, error) {
	if r.newToolHost == nil {
		return nil, ErrNoToolWindow
	}
	if ow, ok := r.host.(*window.Window); ok && !ow.Visible() {
		return nil, window.ErrBadOwner
	}
	if content != nil && (content.WidgetBase().parent != nil || content.WidgetBase().root != nil) {
		return nil, errContentShown
	}
	var opt ToolWindowOptions
	if o != nil {
		opt = *o
	}
	// Made on a host that draws nothing first, so the content is
	// measured at r's settings before the window opens.
	c := NewRoot(sizingHost{}, r.theme)
	c.FollowSystem, c.following = false, false // the owner's theme rules
	c.tool = &toolRoot{owner: r}
	c.NativePopups, c.DialogWindows = r.NativePopups, r.DialogWindows
	c.newDialogHost, c.newToolHost = r.newDialogHost, r.newToolHost
	c.DialogSheets, c.canSheet = r.DialogSheets, r.canSheet
	c.syncToolRoot()
	c.SetContent(content)
	w, h := r.toolWindowSize(content, opt.Width, opt.Height)
	host, err := r.newToolHost(r.host, window.Options{Title: opt.Title, Width: w, Height: h,
		ScreenX: opt.X, ScreenY: opt.Y, Positioned: opt.Positioned})
	if err != nil {
		c.SetContent(nil)
		c.cancelTasks()
		r.retiring = append(r.retiring, c)
		return nil, err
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
	if content != nil {
		startPending(content) // work that waited while it was measured
	}
	c.needLayout, c.dirty = true, true
	c.damageAll()
	onClose := opt.OnClose
	c.OnClose = func() bool {
		if onClose == nil {
			return true
		}
		onClose()
		return false
	}
	r.toolRoots = append(r.toolRoots, c)
	c.syncToolRoot() // joins r's Access
	return c, nil
}

// toolWindowSize returns the size of a tool window for content in the
// logical units of r's host: w and h where given, else content's
// natural size at r's UI scale, at least 1 and at most the owner's
// monitor work area.
func (r *Root) toolWindowSize(content Widget, w, h int) (int, int) {
	maxW, maxH := workArea(r.host)
	if w <= 0 || h <= 0 {
		z := r.zoom()
		var s Size
		if content != nil {
			s = content.Measure(Constraints{MaxW: maxW / z, MaxH: maxH / z})
		}
		if w <= 0 {
			w = int(math.Ceil(s.W * z))
		}
		if h <= 0 {
			h = int(math.Ceil(s.H * z))
		}
	}
	w = max(1, min(w, int(maxW)))
	h = max(1, min(h, int(maxH)))
	return w, h
}

// syncToolRoot copies the owner's theme, Strings, locale, UI scale and
// direction to a tool window's Root, and joins it to the owner's
// Access once its window is open.
func (c *Root) syncToolRoot() {
	o := c.tool.owner
	if c.theme != o.theme {
		c.SetTheme(o.theme)
	}
	if c.strings != o.strings {
		c.strings, c.strTab = o.strings, nil
		c.notifyStrings()
	}
	if o.localeSet && c.tool.locale != o.locale {
		c.tool.locale = o.locale
		c.SetLocale(*o.locale)
	}
	if z := o.zoom(); c.UIScale() != z {
		c.SetUIScale(z)
	}
	if _, sizing := c.host.(sizingHost); c.acc != o.acc && !sizing && !c.hostClosed() {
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

// stepToolRoots frames the tool windows r owns, after r's own frame:
// it copies r's settings to them and lets go of those whose window
// closed.
func (r *Root) stepToolRoots() error {
	defer r.retireDialogs()
	for _, c := range slices.Clone(r.toolRoots) {
		if c.hostClosed() {
			c.closeTool()
			continue
		}
		c.syncToolRoot()
		c.syncToolHeld()
		if err := c.Step(nil); err != nil {
			return err
		}
	}
	return nil
}

// closeTool closes a tool window's window, if still open, and lets go
// of its Root: its content is taken out, so it can show elsewhere.
func (c *Root) closeTool() {
	t := c.tool
	if t == nil {
		return
	}
	c.closeDialogRoots() // its own dialogs and tool windows
	if o := t.owner; o != nil {
		o.toolRoots = slices.DeleteFunc(o.toolRoots, func(x *Root) bool { return x == c })
	}
	switch w := c.content; {
	case w == nil:
	case w.WidgetBase().root != c:
		c.content = nil // already shown in another Root (OnClose docked it again)
	case w.WidgetBase().parent == nil:
		c.SetContent(nil)
	default:
		// In a container that is in no Root yet: it keeps its parent,
		// and leaves this Root.
		detach(w, c)
		c.content = nil
	}
	if !c.hostClosed() {
		if h, ok := c.host.(interface{ Close() }); ok {
			h.Close()
		}
	}
	if c.acc != nil {
		c.acc.remove(c)
	}
	c.cancelTasks()
	if o := t.owner; o != nil {
		o.retiring = append(o.retiring, c)
	}
}

// closeToolRoots closes the tool windows r owns, newest first, as its
// window closes.
func (r *Root) closeToolRoots() {
	for len(r.toolRoots) > 0 {
		r.toolRoots[len(r.toolRoots)-1].closeTool()
	}
}

// ownedRoots returns r's dialog and tool window Roots.
func (r *Root) ownedRoots() []*Root {
	if len(r.toolRoots) == 0 {
		return r.dialogRoots
	}
	return append(slices.Clip(r.dialogRoots), r.toolRoots...)
}

// toolDeadline returns the soonest Deadline of r's tool window Roots,
// or -1.
func (r *Root) toolDeadline() time.Duration {
	d := time.Duration(-1)
	for _, c := range r.toolRoots {
		if x := c.Deadline(); x >= 0 && (d < 0 || x < d) {
			d = x
		}
	}
	return d
}

// ownerKey runs, for a key press a tool window's widgets left unused,
// the owner's menu shortcuts and Actions, and reports whether one ran.
func (c *Root) ownerKey(e *KeyEvent) bool {
	if c.tool == nil || c.modalOpen() {
		return false
	}
	o := c.tool.owner
	if !o.modalOpen() && menuShortcut(o.content, e) {
		return true
	}
	if o.actionShortcut(e) {
		return true
	}
	return o.ownerKey(e) // a tool window's tool window
}

// toolBlocked reports whether a tool window waits for a modal dialog:
// its owner shows one (in a window of its own or in the window), or the
// owner is a tool window or a dialog window that waits in turn (a
// dialog window waits while another dialog window is over it). Its
// input then waits, as the owner's does.
func (c *Root) toolBlocked() bool {
	for r := c; ; {
		switch {
		case r.tool != nil:
			if r.tool.owner.modalOpen() {
				return true
			}
			r = r.tool.owner
		// The dialogs of a Root without a window are not modal to each
		// other.
		case r.dlg != nil && r.dlg.owner != nil && !r.dlg.owner.windowless():
			ds := r.dlg.owner.dialogRoots
			if len(ds) > 0 && ds[len(ds)-1] != r {
				return true
			}
			r = r.dlg.owner
		default:
			return false
		}
	}
}

// syncToolHeld starts or ends a tool window's wait for a modal dialog
// (toolBlocked) and reports whether it waits. When the wait starts, the
// input under way ends (letGo); when it ends, the focus comes back.
func (c *Root) syncToolHeld() bool {
	t := c.tool
	b := c.toolBlocked()
	switch {
	case b && !t.held:
		t.held = true
		t.focus = map[*Root]Widget{}
		c.letGoAll(t.focus)
	case !b && t.held:
		t.held = false
		for r, f := range t.focus {
			if h := r.heldOwner(c); h != nil {
				h.tool.focus[r] = f // waits on: back when that wait ends
				continue
			}
			if r.focus == nil && canFocus(f, r) && r.inScope(f) {
				r.SetFocus(f)
			}
		}
		t.focus = nil
	}
	return b
}

// heldOwner returns the nearest tool Root from r up to c (not c) that
// still waits, walking through the owners of tool and dialog windows,
// or nil.
func (r *Root) heldOwner(c *Root) *Root {
	for x := r; x != nil && x != c; {
		switch {
		case x.tool != nil:
			if x.tool.held {
				return x
			}
			x = x.tool.owner
		case x.dlg != nil:
			x = x.dlg.owner
		default:
			return nil
		}
	}
	return nil
}

// letGoAll runs letGo on c and the Roots of its own dialog and tool
// windows (theirs too), whose events c's Step forwards, keeping the
// focus each had in focus.
func (c *Root) letGoAll(focus map[*Root]Widget) {
	if f := c.letGo(); f != nil {
		focus[c] = f
	}
	for _, o := range slices.Clone(c.ownedRoots()) {
		o.letGoAll(focus)
	}
}

// letGo ends the input under way in a tool window that starts to wait
// (or in one of its own dialog windows), so nothing goes on behind the
// modal dialog: fingers down and a pinch are cancelled, a glide or long
// press stops, a drag inside the window ends with nothing dropped, a
// held press gets PointerCancel, a pointer lock ends, menus close, and
// the focus leaves (a
// key held on a button does not click it; a composition is committed).
// It returns the widget that had the focus.
func (c *Root) letGo() (focus Widget) {
	for _, p := range slices.Clone(c.touch.pts) {
		e := window.TouchEvent{Kind: window.TouchCancel, ID: p.id, Window: p.win, X: p.pos.X, Y: p.pos.Y}
		c.touchEvent(e, p.pos)
		if c.OnEvent != nil {
			c.OnEvent(e) // the app's own touch tracking ends it too
		}
	}
	if w, ok := c.host.(*window.Window); ok {
		w.UnlockPointer() // a lock, or a request not granted yet
	}
	c.touch.afterUp = 0
	if c.touch.pinchW != nil {
		c.touch.pinchTP = false
		c.touchPinchEnd(true)
	}
	c.stopGlide()
	c.cancelHold()
	c.cancelDrag()
	if w := c.capture; w != nil {
		c.capture = nil
		w.Event(&PointerEvent{Kind: PointerCancel})
		w.WidgetBase().pressed = false
		w.WidgetBase().Invalidate()
	}
	c.buttons, c.mods = 0, 0
	c.dismissOutside(nil)
	focus = c.focus
	if focus != nil {
		c.SetFocus(nil)
	}
	return focus
}

// blockedInput returns what a waiting tool window (toolBlocked) gets
// for ev, and false to drop it. Its input under way ended when the wait
// began (letGo), so all user input is dropped: pointer, buttons, keys,
// text, input methods, scrolling, touch, pen, gestures, pointer-lock
// motion, native menu items and the close button. A drag over it is told it left, so the desktop sees no
// target there. The pointer leaving still comes, to end hover.
func blockedInput(ev window.Event) (window.Event, bool) {
	switch e := ev.(type) {
	case window.PointerEvent:
		return ev, e.Kind == window.PointerLeave
	case window.DropEvent:
		if e.Kind != window.DropLeave {
			return window.DropEvent{Window: e.Window, Kind: window.DropLeave}, true
		}
	case window.ButtonEvent, window.KeyEvent, window.TextEvent, window.IMEEvent, window.ScrollEvent,
		window.TouchEvent, window.PenEvent, window.GestureEvent, window.CloseEvent,
		window.MenuEvent, window.RelativeMotionEvent:
		return ev, false
	}
	return ev, true
}
