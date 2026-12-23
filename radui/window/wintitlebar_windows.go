//go:build windows

package window

import "git.radon.win/radon/radgo/radlib/sys/win32"

// Custom title bars on Windows (#282). Untested on real Windows.
//
// The window keeps WS_OVERLAPPEDWINDOW, so it keeps its resize borders,
// shadow, Aero Snap and system menu, and WM_NCCALCSIZE gives the client
// area the caption and the top border: the default rectangle with its
// top put back where the window's top is (plus the frame thickness when
// maximized, as a maximized window hangs that far off the screen).
// WM_NCHITTEST then answers for the part that was the top border (a
// band of the frame's thickness, HTTOP and the corners) and for the
// app's title bar areas: HTCAPTION for TitleBarDrag, which gives moving,
// double-click maximize and the system menu, and HTMAXBUTTON for
// TitleBarMaximize, which makes Windows 11 show Snap Layouts. Mouse
// input over HTMAXBUTTON comes as non-client messages; they are turned
// back into client ones, so the app's button sees hover and clicks, and
// kept from DefWindowProc, which would draw a classic button there.
// WM_NCACTIVATE is answered with lParam -1, so activation changes
// repaint no caption.

const (
	wmNCMouseMove     = 0x00A0
	wmNCLButtonDown   = 0x00A1
	wmNCLButtonUp     = 0x00A2
	wmNCLButtonDblClk = 0x00A3
	wmNCMouseLeave    = 0x02A2
	htMaxButton       = 9
	htTop             = 12
	htTopLeft         = 13
	htTopRight        = 14
	smCYSizeFrame     = 33
	smCXPaddedBorder  = 92
)

// adjustRect is AdjustWindowRectExForDpi for the window's style; with a
// custom title bar the window's top is the content's top.
func (ww *winWindow) adjustRect(r *win32.Rect, dpi uint32) {
	top := r.Top
	_ = win32.AdjustWindowRectExForDpi(r, ww.style, false, ww.exStyle, dpi)
	if ww.opts.CustomTitleBar {
		r.Top = top
	}
}

// frameThickness is the height of the resizing frame at the window's
// scale, device pixels.
func (ww *winWindow) frameThickness() int32 {
	dpi := uint32(ww.w.scale*96 + 0.5)
	return win32.GetSystemMetricsForDpi(smCYSizeFrame, dpi) + win32.GetSystemMetricsForDpi(smCXPaddedBorder, dpi)
}

// titleBarMessage handles the messages a custom title bar changes, and
// reports whether it did.
func (ww *winWindow) titleBarMessage(h win32.HWND, msg uint32, wp, lp uintptr) (uintptr, bool) {
	if !ww.opts.CustomTitleBar || ww.popup != nil {
		return 0, false
	}
	switch msg {
	case win32.WM_NCCALCSIZE:
		if wp == 0 {
			return 0, false
		}
		r := win32.FromLParam[win32.Rect](lp) // NCCALCSIZE_PARAMS.rgrc[0]
		top := r.Top
		win32.DefWindowProc(h, msg, wp, lp)
		r.Top = top
		if win32.IsZoomed(h) && !ww.fullscreen {
			r.Top += ww.frameThickness()
		}
		return 0, true
	case win32.WM_NCHITTEST:
		return ww.hitTest(h, lp), true
	case win32.WM_NCACTIVATE:
		return win32.DefWindowProc(h, msg, wp, ^uintptr(0)), true
	case wmNCMouseMove, wmNCLButtonDown, wmNCLButtonDblClk, wmNCLButtonUp:
		if wp != htMaxButton {
			return 0, false
		}
		p := win32.ScreenToClient(h, win32.Point{X: win32.XLParam(lp), Y: win32.YLParam(lp)})
		clientLP := uintptr(uint16(p.X)) | uintptr(uint16(p.Y))<<16
		if msg != wmNCMouseMove {
			client := map[uint32]uint32{wmNCLButtonDown: win32.WM_LBUTTONDOWN,
				wmNCLButtonDblClk: win32.WM_LBUTTONDOWN, wmNCLButtonUp: win32.WM_LBUTTONUP}[msg]
			ww.handle(h, client, 0, clientLP)
			return 0, true
		}
		// Not the client WM_MOUSEMOVE path: that arms leave tracking
		// for the client area, which the pointer is not in, so Windows
		// would answer with a WM_MOUSELEAVE at once and the button's
		// hover would flicker.
		w := ww.w
		x, y := ww.pos(p.X, p.Y)
		ww.lastX, ww.lastY = x, y
		kind := PointerMove
		if !ww.inContent {
			ww.inContent = true
			kind = PointerEnter
		}
		ww.trackLeave(h, trackNonClient)
		ww.b.app.push(PointerEvent{w, kind, x, y, ww.b.mods()})
		return 0, true
	case wmNCMouseLeave:
		if ww.mouseTrack == trackNonClient {
			ww.mouseTrack = trackNone
		}
		if ww.hoverStays(h, trackNonClient) {
			return 0, true
		}
		if ww.inContent {
			ww.inContent = false
			if len(ww.held) == 0 {
				ww.b.app.push(PointerEvent{ww.w, PointerLeave, ww.lastX, ww.lastY, ww.b.mods()})
			}
		}
		return 0, true
	}
	return 0, false
}

// hitTest answers WM_NCHITTEST for a custom title bar; lp holds the
// point in screen coordinates.
func (ww *winWindow) hitTest(h win32.HWND, lp uintptr) uintptr {
	if r := win32.DefWindowProc(h, win32.WM_NCHITTEST, 0, lp); r != win32.HTCLIENT {
		return r
	}
	p := win32.ScreenToClient(h, win32.Point{X: win32.XLParam(lp), Y: win32.YLParam(lp)})
	if !win32.IsZoomed(h) && !ww.fullscreen {
		if f := ww.frameThickness(); p.Y < f {
			corner := 2 * f
			switch rc, _ := win32.GetClientRect(h); {
			case p.X < corner:
				return htTopLeft
			case p.X >= rc.Width()-corner:
				return htTopRight
			}
			return htTop
		}
	}
	s := ww.w.scale
	switch ww.w.titleBarPart(float64(p.X)/s, float64(p.Y)/s) {
	case TitleBarDrag:
		return win32.HTCAPTION
	case TitleBarMaximize:
		return htMaxButton
	}
	return win32.HTCLIENT
}

// mouseTrack is the leave tracking a window has armed.
type mouseTrack uint8

const (
	trackNone mouseTrack = iota
	trackClient
	trackNonClient
)

// trackLeave arms leave tracking for the area the pointer moved in,
// when it is not armed for it already, and notes that a move came.
func (ww *winWindow) trackLeave(h win32.HWND, t mouseTrack) {
	ww.rearmed = false
	if ww.mouseTrack == t {
		return
	}
	flags := uint32(win32.TME_LEAVE)
	if t == trackNonClient {
		flags |= win32.TME_NONCLIENT
	}
	_ = win32.TrackMouseEventFor(h, flags, 0)
	ww.mouseTrack = t
}

// hoverStays is called on a leave from area from (client or
// non-client). With a custom title bar, the pointer that left the
// client area for the maximize button, or the button for the client
// area, is still over the app's content: it arms tracking for the
// other area, so the app sees no Leave and Enter, and reports true.
// Only one leave in a row is taken so: a pointer that Windows keeps
// reporting gone (another window over ours) gets its Leave.
func (ww *winWindow) hoverStays(h win32.HWND, from mouseTrack) bool {
	if !ww.opts.CustomTitleBar || ww.popup != nil || !ww.inContent || ww.rearmed {
		return false
	}
	p, err := win32.GetCursorPos()
	if err != nil {
		return false
	}
	lp := uintptr(uint16(p.X)) | uintptr(uint16(p.Y))<<16
	to := trackClient
	want := uintptr(win32.HTCLIENT)
	if from == trackClient {
		to, want = trackNonClient, htMaxButton
	}
	if ww.hitTest(h, lp) != want {
		return false
	}
	ww.trackLeave(h, to)
	ww.rearmed = true
	return true
}
