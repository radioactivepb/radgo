//go:build linux

package window

import "git.radon.win/radon/radgo/internal/x11"

// Custom title bars on X11 (#282).
//
// The window asks the window manager for no decorations with
// _MOTIF_WM_HINTS, the hint every common window manager honours, so it
// has no frame: no title bar, no border and no shadow. It resizes from a
// band inside its own edges, where the cursor shows the resize arrow
// and a press starts an EWMH _NET_WM_MOVERESIZE size request; a press on
// a TitleBarDrag area starts a move the same way. The press's implicit
// grab is released first, as EWMH asks, so the window manager can take
// the pointer; the app sees neither the press nor its release. A double
// click there toggles maximized (_NET_WM_STATE), and a right click asks
// for the window menu with _GTK_SHOW_WINDOW_MENU, which Mutter, KWin and
// a few others answer. Without a window manager none of these do
// anything.

// _NET_WM_MOVERESIZE directions.
const (
	x11MoveResizeTopLeft = iota
	x11MoveResizeTop
	x11MoveResizeTopRight
	x11MoveResizeRight
	x11MoveResizeBottomRight
	x11MoveResizeBottom
	x11MoveResizeBottomLeft
	x11MoveResizeLeft
	x11MoveResizeMove
)

// Resize band metrics, logical pixels: how far in from each edge the
// band reaches, and how far along an edge a corner zone reaches.
const (
	x11TitleBand   = 6
	x11TitleCorner = 16
)

// x11TitleBar is a custom-title-bar window's state.
type x11TitleBar struct {
	hoverDir  int // the resize direction under the pointer, plus 1; 0 none
	lastClick uint32
	lastX     float64
	lastY     float64
	// swallow has bit n set while the release of button n belongs to
	// a press titleBarPress took: the app never saw that press, so it
	// must not see the release either (x11Window.button drops it).
	swallow uint32
}

// decorationsChanged asks for the window manager's decorations or for none.
func (ww *x11Window) decorationsChanged() {
	ww.w.setSystemTitleBar(true)
	ww.setDecorations(!ww.w.undecorated && !ww.w.customTitle)
	ww.b.c.Flush()
}

var _ decorationsBackend = (*x11Window)(nil)

// setDecorations sets _MOTIF_WM_HINTS to all decorations or none.
func (ww *x11Window) setDecorations(on bool) {
	c := ww.b.c
	atom, err := c.InternAtom("_MOTIF_WM_HINTS", false)
	if err != nil {
		return
	}
	const hintsDecorations = 2
	all := uint32(0)
	if on {
		all = 1
	}
	c.ChangeProperty32(ww.id, atom, atom, hintsDecorations, 0, all, 0, 0) // flags, functions, decorations, input mode, status
}

// resizeDir returns the _NET_WM_MOVERESIZE size direction for logical
// content point (x, y) in the resize band, or -1.
func (ww *x11Window) resizeDir(x, y float64) int {
	w := ww.w
	if !w.customTitle || ww.pop != nil || w.state.Maximized || w.state.Fullscreen {
		return -1
	}
	W, H := float64(w.width), float64(w.height)
	l, r, t, bt := x < x11TitleBand, x >= W-x11TitleBand, y < x11TitleBand, y >= H-x11TitleBand
	cl, cr, ct, cb := x < x11TitleCorner, x >= W-x11TitleCorner, y < x11TitleCorner, y >= H-x11TitleCorner
	switch {
	case t && cl || l && ct:
		return x11MoveResizeTopLeft
	case t && cr || r && ct:
		return x11MoveResizeTopRight
	case bt && cl || l && cb:
		return x11MoveResizeBottomLeft
	case bt && cr || r && cb:
		return x11MoveResizeBottomRight
	case t:
		return x11MoveResizeTop
	case bt:
		return x11MoveResizeBottom
	case l:
		return x11MoveResizeLeft
	case r:
		return x11MoveResizeRight
	}
	return -1
}

// titleBarHover shows the resize cursor over the resize band.
func (ww *x11Window) titleBarHover(x, y float64) {
	if !ww.w.customTitle {
		return
	}
	if d := ww.resizeDir(x, y) + 1; d != ww.tbar.hoverDir {
		ww.tbar.hoverDir = d
		ww.b.applyCursor(ww)
	}
}

// titleBarCursor is the cursor the resize band shows, or false outside
// it.
func (ww *x11Window) titleBarCursor() (Cursor, bool) {
	switch ww.tbar.hoverDir - 1 {
	case x11MoveResizeTopLeft, x11MoveResizeBottomRight:
		return CursorResizeNWSE, true
	case x11MoveResizeTopRight, x11MoveResizeBottomLeft:
		return CursorResizeNESW, true
	case x11MoveResizeTop, x11MoveResizeBottom:
		return CursorResizeNS, true
	case x11MoveResizeLeft, x11MoveResizeRight:
		return CursorResizeEW, true
	}
	return 0, false
}

// titleBarPress handles a press on the resize band or a TitleBarDrag
// area, and reports whether it did (the app then never sees it, nor
// its release).
//
// Pointer lock (#279) wins over the title bar: applyCursor shows its
// hidden cursor over titleBarCursor, motion runs lockMotion before
// titleBarHover, and titleBarPress returns false while the window holds
// the lock.
func (ww *x11Window) titleBarPress(ie x11.InputEvent) bool {
	if ie.Detail < 32 {
		ww.tbar.swallow &^= 1 << ie.Detail // a new press: the old release is not coming
	}
	if !ww.titleBarTake(ie) {
		return false
	}
	if ie.Detail < 32 {
		ww.tbar.swallow |= 1 << ie.Detail
	}
	return true
}

// swallowRelease reports whether the release ie ends a press that
// titleBarPress took, and forgets that press.
func (ww *x11Window) swallowRelease(ie x11.InputEvent) bool {
	if ie.Detail >= 32 || ww.tbar.swallow&(1<<ie.Detail) == 0 {
		return false
	}
	ww.tbar.swallow &^= 1 << ie.Detail
	return true
}

// titleBarTake is titleBarPress without the release bookkeeping.
func (ww *x11Window) titleBarTake(ie x11.InputEvent) bool {
	w := ww.w
	if !w.customTitle || ww.pop != nil {
		return false
	}
	if ww.b != nil && ww.b.plock.ww == ww {
		return false // the window holds the pointer lock: presses go to the app
	}
	x, y := ww.pos(ie)
	if ie.Detail == 1 {
		if d := ww.resizeDir(x, y); d >= 0 {
			ww.moveResize(ie, d)
			return true
		}
	}
	if w.titleBarPart(x, y) != TitleBarDrag {
		return false
	}
	switch ie.Detail {
	case 1:
		if doubleClick(ww.tbar.lastClick, ie.Time, ww.tbar.lastX, ww.tbar.lastY, x, y) {
			ww.tbar.lastClick = 0
			ww.releaseImplicitGrab() // as a move would: the release need not come here
			ww.setMaximized(!w.state.Maximized)
			return true
		}
		ww.tbar.lastClick, ww.tbar.lastX, ww.tbar.lastY = ie.Time, x, y
		ww.moveResize(ie, x11MoveResizeMove)
	case 3:
		ww.showWindowMenu(ie)
	case 4, 5, 6, 7:
		return false // the wheel scrolls the app's title bar (tabs)
	}
	return true
}

// releaseImplicitGrab ungrabs the pointer the press grabbed, so the
// window manager can grab it.
func (ww *x11Window) releaseImplicitGrab() {
	b := ww.b
	if b.xi != nil && b.xiPress != 0 {
		b.xi.UngrabDevice(b.xiPress)
	}
	b.c.UngrabPointer()
}

func (ww *x11Window) moveResize(ie x11.InputEvent, dir int) {
	b := ww.b
	atom, err := b.c.InternAtom("_NET_WM_MOVERESIZE", false)
	if err != nil {
		return
	}
	ww.releaseImplicitGrab()
	ev := x11.ClientMessage(ww.id, atom, uint32(int32(ie.RootX)), uint32(int32(ie.RootY)), uint32(dir), uint32(ie.Detail), 1)
	b.c.SendEvent(false, b.scr.Root, x11.SubstructureNotify|x11.SubstructureRedirect, ev)
	b.c.Flush()
}

func (ww *x11Window) showWindowMenu(ie x11.InputEvent) {
	b := ww.b
	atom, err := b.c.InternAtom("_GTK_SHOW_WINDOW_MENU", false)
	if err != nil {
		return
	}
	ww.releaseImplicitGrab()
	dev := uint32(2) // the core pointer's master, without XI2
	if b.xiPress != 0 {
		dev = uint32(b.xiPress)
	}
	ev := x11.ClientMessage(ww.id, atom, dev, uint32(int32(ie.RootX)), uint32(int32(ie.RootY)))
	b.c.SendEvent(false, b.scr.Root, x11.SubstructureNotify|x11.SubstructureRedirect, ev)
	b.c.Flush()
}
