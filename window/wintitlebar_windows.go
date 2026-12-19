//go:build windows

package window

import "git.radon.win/radon/radlib-go/v2/sys/win32"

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
	_ = win32.AdjustWindowRectExForDpi(r, ww.style, false, 0, dpi)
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
		if r := win32.DefWindowProc(h, msg, wp, lp); r != win32.HTCLIENT {
			return r, true
		}
		p := win32.ScreenToClient(h, win32.Point{X: win32.XLParam(lp), Y: win32.YLParam(lp)})
		if !win32.IsZoomed(h) && !ww.fullscreen {
			if f := ww.frameThickness(); p.Y < f {
				corner := 2 * f
				switch rc, _ := win32.GetClientRect(h); {
				case p.X < corner:
					return htTopLeft, true
				case p.X >= rc.Width()-corner:
					return htTopRight, true
				}
				return htTop, true
			}
		}
		s := ww.w.scale
		switch ww.w.titleBarPart(float64(p.X)/s, float64(p.Y)/s) {
		case TitleBarDrag:
			return win32.HTCAPTION, true
		case TitleBarMaximize:
			return htMaxButton, true
		}
		return win32.HTCLIENT, true
	case win32.WM_NCACTIVATE:
		return win32.DefWindowProc(h, msg, wp, ^uintptr(0)), true
	case wmNCMouseMove, wmNCLButtonDown, wmNCLButtonDblClk, wmNCLButtonUp:
		if wp != htMaxButton {
			return 0, false
		}
		client := map[uint32]uint32{wmNCMouseMove: win32.WM_MOUSEMOVE, wmNCLButtonDown: win32.WM_LBUTTONDOWN,
			wmNCLButtonDblClk: win32.WM_LBUTTONDOWN, wmNCLButtonUp: win32.WM_LBUTTONUP}[msg]
		p := win32.ScreenToClient(h, win32.Point{X: win32.XLParam(lp), Y: win32.YLParam(lp)})
		ww.handle(h, client, 0, uintptr(uint16(p.X))|uintptr(uint16(p.Y))<<16)
		if msg == wmNCMouseMove {
			_ = win32.TrackMouseEventFor(h, win32.TME_LEAVE|win32.TME_NONCLIENT, 0)
		}
		return 0, true
	case wmNCMouseLeave:
		if ww.inContent {
			ww.handle(h, win32.WM_MOUSELEAVE, 0, 0)
		}
		return 0, true
	}
	return 0, false
}
