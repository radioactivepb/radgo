package window

import "git.radon.win/radon/radgo/radlib/sys/win32"

// cornerPreference is what to ask of Windows 11. It rounds windows with a
// frame by itself, a custom title bar's included, but not one whose client
// area is all of the window. It keeps maximized and snapped windows square
// whatever is asked for.
func (ww *winWindow) cornerPreference() uint32 {
	switch {
	case ww.w.corners == CornersSquare:
		return win32.DWMWCP_DONOTROUND
	case ww.w.corners == CornersRound, ww.bare && !ww.w.translucent:
		return win32.DWMWCP_ROUND
	}
	return win32.DWMWCP_DEFAULT
}

// applyCorners tells Windows of the corners if that has changed. It reports
// false on Windows 10, which has square ones only. UI thread only.
func (ww *winWindow) applyCorners() bool {
	want := ww.cornerPreference()
	if ww.destroyed {
		return false
	}
	if want == ww.cornersTold {
		return true
	}
	if win32.DwmSetWindowAttribute(ww.hwnd, win32.DWMWA_WINDOW_CORNER_PREFERENCE, want) != nil {
		return false
	}
	ww.cornersTold = want
	return true
}

func (h winWin) cornersChanged() (can bool) {
	h.call(func() { can = h.ww.applyCorners() })
	return can
}

var _ cornersBackend = winWin{}
