//go:build linux

package window

import (
	"math"
	"os"
	"strconv"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/gfx"
)

// X11 popups are override-redirect windows, which the window manager
// leaves alone, placed by PlacePopup against the monitor under the
// anchor (x11monitor_linux.go: RandR monitors, else the root window), in
// the root coordinates of the top-level window's content.
//
// Under a compositing manager (one owns _NET_WM_CM_Sn) and with a
// depth-32 visual, a popup is an ARGB window covering its margin too, so
// the shadow shows. Otherwise the window covers only the inner
// rectangle and the margin of the framebuffer is not shown: offX and
// offY are where the window starts in the framebuffer.
//
// Grab: a grabbing popup grabs the pointer and the keyboard with owner
// events, so the app's own windows get their input as usual and
// everything else comes to the popup: a press outside the app's windows
// dismisses the grabbing popups (CloseEvent) and is swallowed, as on
// Wayland. Grabbing popups are also dismissed when the app loses the
// keyboard focus and when the top-level window moves. When a grabbing
// popup closes, the grab goes back to the nearest grabbing popup below
// it. If the grab fails (another client holds one), only the focus and
// move rules apply.

type x11PopupAtoms struct {
	ok                                  bool
	windowType, popupMenu, dropdownMenu uint32
	tooltip, compositor                 uint32
}

// x11Popup is a popup's part of an x11Window.
type x11Popup struct {
	parent     *x11Window // the window it was opened over
	top        *x11Window // the top-level window
	o          PopupOptions
	argb       bool
	offX, offY int // device pixels of the framebuffer left of and above the window
	winW, winH int // the X window's size
	grab       bool
	dismissed  bool
}

func (b *x11Backend) popupAtoms() x11PopupAtoms {
	if b.patoms.ok {
		return b.patoms
	}
	as, err := b.c.InternAtoms("_NET_WM_WINDOW_TYPE", "_NET_WM_WINDOW_TYPE_POPUP_MENU", "_NET_WM_WINDOW_TYPE_DROPDOWN_MENU",
		"_NET_WM_WINDOW_TYPE_TOOLTIP", "_NET_WM_CM_S"+strconv.Itoa(b.c.Display.Screen))
	if err == nil {
		b.patoms = x11PopupAtoms{true, as[0], as[1], as[2], as[3], as[4]}
	}
	return b.patoms
}

// argbVisual returns the depth-32 visual and its colormap when a
// compositing manager would show their alpha.
func (b *x11Backend) argbVisual() (x11.Visual, uint32, bool) {
	at := b.popupAtoms()
	if !at.ok || os.Getenv("RADUI_X11_NOARGB") != "" {
		return x11.Visual{}, 0, false
	}
	if owner, err := b.c.GetSelectionOwner(at.compositor); err != nil || owner == 0 {
		return x11.Visual{}, 0, false
	}
	v, ok := b.scr.FindVisualDepth(32)
	if !ok || !x11Has32bpp(b.c.Setup.Formats, 32) {
		return x11.Visual{}, 0, false
	}
	if b.argbCmap == 0 {
		id, err := b.c.NewID()
		if err != nil || b.c.CreateColormap(id, b.scr.Root, v.ID) != nil {
			return x11.Visual{}, 0, false
		}
		b.argbCmap = id
	}
	return v, b.argbCmap, true
}

func (b *x11Backend) newPopup(w, parent *Window, o PopupOptions) (windowBackend, error) {
	pw, ok := parent.be.(*x11Window)
	if !ok {
		return nil, ErrNoPopups
	}
	top := pw
	if pw.pop != nil {
		top = pw.pop.top
	}
	c := b.c
	id, err := c.NewID()
	if err != nil {
		return nil, err
	}
	gc, err := c.NewID()
	if err != nil {
		return nil, err
	}
	w.scale = b.scale
	ww := &x11Window{b: b, w: w, id: id, gc: gc, depth: b.visual.Depth,
		pop: &x11Popup{parent: pw, top: top, o: o, grab: o.Grab}}
	visual, cmap := b.visual.ID, b.cmap
	if v, cm, ok := b.argbVisual(); ok {
		visual, cmap, ww.depth, ww.pop.argb = v.ID, cm, 32, true
	}
	x, y := ww.place(o)
	vals := x11.Values{
		{Bit: x11.CWBackPixel, Val: 0},
		{Bit: x11.CWBorderPixel, Val: 0},
		{Bit: x11.CWBitGravity, Val: 1},
		{Bit: x11.CWOverrideRedirect, Val: 1},
		{Bit: x11.CWEventMask, Val: x11.KeyPressMask | x11.KeyReleaseMask | x11.ButtonPressMask |
			x11.ButtonReleaseMask | x11.EnterWindowMask | x11.LeaveWindowMask | x11.PointerMotionMask | x11.ExposureMask},
	}
	if cmap != 0 {
		vals = append(vals, struct{ Bit, Val uint32 }{x11.CWColormap, cmap})
	}
	if err := c.CreateWindow(id, b.scr.Root, int16(x), int16(y), uint16(ww.pop.winW), uint16(ww.pop.winH),
		ww.depth, visual, vals); err != nil {
		return nil, err
	}
	if err := c.CreateGC(gc, id); err != nil {
		return nil, err
	}
	b.selectXI(id)
	b.dndAware(id)
	if at := b.popupAtoms(); at.ok {
		typ := at.popupMenu
		switch {
		case o.Passive:
			typ = at.tooltip
		case o.Side.below() && o.Anchor.W > 0 && pw.pop == nil:
			typ = at.dropdownMenu // under a button of the window, such as a menu bar's or a dropdown's
		}
		c.ChangeProperty32(id, at.windowType, x11.AtomAtom, typ)
	}
	c.ChangeProperty32(id, x11.AtomWMTransientFor, x11.AtomWindow, top.id)
	c.ChangeProperty32(id, b.atoms.netWMPid, x11.AtomCardinal, uint32(os.Getpid()))
	if o.Passive {
		c.ClearInputShape(id)
	}
	if err := c.MapWindow(id); err != nil {
		return nil, err
	}
	b.windows[id] = ww
	b.popups = append(b.popups, ww)
	if o.Grab {
		b.takeGrab(ww)
	}
	if err := c.Sync(); err != nil {
		return nil, err
	}
	ww.pxW, ww.pxH = w.FramebufferSize()
	w.wantFrame()
	fw, fh := w.FramebufferSize()
	b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
	return ww, nil
}

// place works out where a popup for o goes: it sets the logical size and
// position, the window's size and offset in the framebuffer, and returns
// the window's root position.
func (ww *x11Window) place(o PopupOptions) (x, y int) {
	b, p, w := ww.b, ww.pop, ww.w
	s := b.scale
	ox, oy := 0, 0
	if tx, ty, err := b.c.TranslateCoordinates(p.top.id, b.scr.Root, 0, 0); err == nil {
		ox, oy = int(tx), int(ty)
	}
	p.top.orgX, p.top.orgY = ox, oy
	// The anchor is clipped to the parent: the top-level's content, or a
	// parent popup's inner rectangle.
	parent := gfx.Rect{W: float64(p.top.w.width), H: float64(p.top.w.height)}
	if pp := p.parent; pp.pop != nil {
		px, py := pp.w.Position()
		m := float64(pp.w.margin)
		parent = gfx.Rect{X: float64(px) + m, Y: float64(py) + m, W: float64(pp.w.width) - 2*m, H: float64(pp.w.height) - 2*m}
	}
	anchor := clipRect(o.Anchor, parent)
	ax, ay := float64(ox)+(anchor.X+anchor.W/2)*s, float64(oy)+(anchor.Y+anchor.H/2)*s
	mon := b.monitorAt(int(ax), int(ay))
	screen := gfx.Rect{X: (mon.X - float64(ox)) / s, Y: (mon.Y - float64(oy)) / s, W: mon.W / s, H: mon.H / s}
	m := float64(o.Margin)
	// A popup larger than the monitor is cut to it, as macOS does and
	// Wayland's resize adjustment does; the ResizeEvent reports the
	// smaller size, and menus scroll (#56, #160). p.o keeps the size
	// asked for.
	o.Width = min(o.Width, max(1, int(math.Floor(screen.W))))
	o.Height = min(o.Height, max(1, int(math.Floor(screen.H))))
	lx, ly := x11PopupPos(anchor, o.Side, float64(o.Width), float64(o.Height), screen, m)
	w.width, w.height = o.Width+2*o.Margin, o.Height+2*o.Margin
	w.setPosition(int(lx), int(ly))
	fw, fh := w.FramebufferSize()
	off := 0
	if !p.argb {
		off = min(scaled(o.Margin, s), (fw-1)/2, (fh-1)/2)
	}
	p.offX, p.offY = off, off
	p.winW, p.winH = clampPx(fw-2*off), clampPx(fh-2*off)
	return ox + int(math.Round(lx*s)) + off, oy + int(math.Round(ly*s)) + off
}

// x11PopupPos returns the window position, in logical units, of a popup
// of content size w by h with a margin m around it. The empty axes of a
// point anchor are rounded first, so PlacePopup returns whole numbers
// (away from slides) and Above and Left, which subtract the popup size
// from the point, round a negative half as axisSpan does on Wayland.
// The spans of a rect anchor are widened outward, as anchorRect does.
func x11PopupPos(anchor gfx.Rect, side PopupSide, w, h float64, screen gfx.Rect, m float64) (x, y float64) {
	anchor.X, anchor.W = x11AnchorAxis(anchor.X, anchor.W)
	anchor.Y, anchor.H = x11AnchorAxis(anchor.Y, anchor.H)
	x, y = PlacePopup(anchor, side, w, h, screen)
	return popupOrigin(x, m), popupOrigin(y, m)
}

// x11AnchorAxis snaps one anchor axis as axisSpan does on Wayland: a
// point is rounded, a span is widened outward (floor the start, ceil
// the end), so a rect with fractional edges lands on the same unit.
func x11AnchorAxis(pos, size float64) (float64, float64) {
	if size <= 0 {
		return math.Round(pos), size
	}
	lo := math.Floor(pos)
	return lo, math.Ceil(pos+size) - lo
}

// popupOrigin returns the window position, in logical units, of a popup
// whose content is placed at v with a margin m around it. v is rounded
// before the margin is subtracted, as axisSpan rounds a point on
// Wayland: rounding v-m would round a negative half away from zero and
// land one unit before Wayland (v=0.5, m=4).
func popupOrigin(v, m float64) float64 { return math.Round(v) - m }

// clipRect clips r to c; an r outside c becomes a point on c's edge.
func clipRect(r, c gfx.Rect) gfx.Rect {
	x0, y0 := max(c.X, min(r.X, c.X+c.W)), max(c.Y, min(r.Y, c.Y+c.H))
	x1, y1 := max(x0, min(r.X+r.W, c.X+c.W)), max(y0, min(r.Y+r.H, c.Y+c.H))
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func (ww *x11Window) reposition(o PopupOptions) bool {
	p := ww.pop
	if p == nil || p.dismissed {
		return false
	}
	o.Grab, o.Passive = p.o.Grab, p.o.Passive
	p.o = o
	w := ww.w
	oldW, oldH := w.width, w.height
	x, y := ww.place(o)
	ww.b.c.ConfigureWindow(ww.id, x11.Values{{Bit: x11.ConfigX, Val: uint32(int32(x))}, {Bit: x11.ConfigY, Val: uint32(int32(y))},
		{Bit: x11.ConfigWidth, Val: uint32(p.winW)}, {Bit: x11.ConfigHeight, Val: uint32(p.winH)}})
	ww.pxW, ww.pxH = w.FramebufferSize()
	if w.width != oldW || w.height != oldH {
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
	}
	ww.full = true
	w.wantFrame()
	ww.b.c.Flush()
	return true
}

// takeGrab grabs the pointer and the keyboard for a popup.
func (b *x11Backend) takeGrab(ww *x11Window) {
	if l := b.plock.ww; l != nil {
		l.unlockPointer() // the popup's grab replaces the lock's
	}
	b.ptrGrab = b.grabPointer(ww.id)
	if b.ptrGrab {
		b.heldGrab = nil          // replaced
		b.dnd.pressGrabbed = true // a held button's implicit grab is over
	}
	st, err := b.c.GrabKeyboard(ww.id)
	b.kbGrab = err == nil && st == x11.GrabSuccess
	b.grabber = nil
	if b.ptrGrab || b.kbGrab {
		b.grabber = ww
	}
}

// releaseGrab hands the grab held by a popup that is going away to the
// nearest grabbing popup below it, or releases it.
func (b *x11Backend) releaseGrab(ww *x11Window) {
	if b.grabber != ww {
		return
	}
	for p := ww.pop.parent; p.pop != nil; p = p.pop.parent {
		if p.pop.grab && !p.pop.dismissed {
			b.takeGrab(p)
			return
		}
	}
	if b.ptrGrab && !b.holdPointer(ww) {
		b.ungrabPointer()
	}
	if b.kbGrab {
		b.c.UngrabKeyboard()
	}
	b.grabber, b.ptrGrab, b.kbGrab = nil, false, false
}

// dismiss hides popups, topmost first, and tells the app the desktop
// closed them. They are all marked first, so that the grab is not handed
// from one to the next on the way.
func (b *x11Backend) dismiss(ps ...*x11Window) {
	var todo []*x11Window
	for _, ww := range ps {
		if !ww.pop.dismissed {
			ww.pop.dismissed = true
			todo = append(todo, ww)
		}
	}
	for _, ww := range todo {
		b.c.UnmapWindow(ww.id)
		b.releaseGrab(ww)
		b.app.push(CloseEvent{ww.w})
	}
}

// dismissGrabbing dismisses every grabbing popup.
func (b *x11Backend) dismissGrabbing() {
	var ps []*x11Window
	for i := len(b.popups) - 1; i >= 0; i-- {
		if ww := b.popups[i]; ww.pop.grab {
			ps = append(ps, ww)
		}
	}
	b.dismiss(ps...)
}

// dismissAll dismisses every popup of a top-level window.
func (b *x11Backend) dismissAll(top *x11Window) {
	var ps []*x11Window
	for i := len(b.popups) - 1; i >= 0; i-- {
		if ww := b.popups[i]; ww.pop.top == top {
			ps = append(ps, ww)
		}
	}
	b.dismiss(ps...)
}

// closePopup is the popup part of close.
func (ww *x11Window) closePopup() {
	b := ww.b
	b.releaseGrab(ww)
	for i, p := range b.popups {
		if p == ww {
			b.popups = append(b.popups[:i], b.popups[i+1:]...)
			break
		}
	}
}

// outside reports whether an event's position lies outside a popup's
// window: with a grab, the pointer is then over another client's window.
func (ww *x11Window) outside(ie x11.InputEvent) bool {
	p := ww.pop
	return p != nil && (ie.X < 0 || ie.Y < 0 || int(ie.X) >= p.winW || int(ie.Y) >= p.winH)
}

// topMoved dismisses a top-level window's popups when it has moved
// since they were placed.
func (ww *x11Window) topMoved() {
	b := ww.b
	has := false
	for _, p := range b.popups {
		if p.pop.top == ww && !p.pop.dismissed {
			has = true
		}
	}
	if !has {
		return
	}
	x, y, err := b.c.TranslateCoordinates(ww.id, b.scr.Root, 0, 0)
	if err == nil {
		// findMonitor, at the end of this batch, can use this position.
		ww.rootX, ww.rootY, ww.rootFresh = int(x), int(y), true
		ww.geomDirty = true // so updateMonitors uses and clears rootFresh
	}
	if err == nil && (int(x) != ww.orgX || int(y) != ww.orgY) {
		b.dismissAll(ww)
	}
}

// popupRect is a popup's inner rectangle for tests, in top-level
// coordinates.
func (ww *x11Window) popupRect() gfx.Rect {
	x, y := ww.w.Position()
	m := ww.w.margin
	return gfx.Rect{X: float64(x + m), Y: float64(y + m), W: float64(ww.w.width - 2*m), H: float64(ww.w.height - 2*m)}
}
