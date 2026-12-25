//go:build windows

package window

import "git.radon.win/radon/radgo/radlib/sys/win32"

// Hide, Show, Activate, SetKeepAbove and RequestAttention on Windows. They
// run on the UI thread (winWin). Hide and Show run in the owned-window
// tests, on GitHub's runners and a real Windows 11 PC; the others are
// untested.

// wmShowWindow comes before Windows shows or hides a window for another
// one's sake, among others.
const wmShowWindow = 0x0018

func (ww *winWindow) hide() {
	ww.releaseOwner() // before the window goes (win32owned_windows.go)
	win32.ShowWindow(ww.hwnd, win32.SW_HIDE)
	ww.offScreen()
}

// offScreen is for a window that was hidden or minimized: Windows leaves it
// the capture of a button held in it, and sends no WM_MOUSELEAVE.
func (ww *winWindow) offScreen() {
	in := ww.inContent
	ww.inContent = false
	if len(ww.held) > 0 && win32.GetCapture() == ww.hwnd {
		win32.ReleaseCapture() // WM_CAPTURECHANGED gives the releases and the leave
	} else if in {
		ww.b.app.push(PointerEvent{ww.w, PointerLeave, ww.lastX, ww.lastY, ww.b.mods()})
	}
}

func (ww *winWindow) show() {
	// SW_SHOWNA: shown in its old place and state, without taking
	// activation; Activate does that.
	cmd := int32(win32.SW_SHOWNA)
	switch ww.showMax {
	case 1:
		cmd = win32.SW_SHOWMAXIMIZED
	case -1:
		cmd = win32.SW_SHOWNOACTIVATE // as restored, unlike SW_SHOWNA
	}
	ww.showMax = 0
	win32.ShowWindow(ww.hwnd, cmd)
	ww.ownerDown = false
	ww.holdOwner()
	ww.sync()
}

func (ww *winWindow) activate(string) bool {
	if win32.IsIconic(ww.hwnd) {
		win32.ShowWindow(ww.hwnd, win32.SW_RESTORE)
	}
	ok := win32.SetForegroundWindow(ww.hwnd)
	ww.sync()
	return ok
}

func (ww *winWindow) setKeepAbove(on bool) bool {
	after := win32.HWND_NOTOPMOST
	if on {
		after = win32.HWND_TOPMOST
	}
	return win32.SetWindowPos(ww.hwnd, after, 0, 0, 0, 0,
		win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE|win32.SWP_NOOWNERZORDER) == nil
}

// requestAttention flashes the task bar button until the window comes
// to the foreground. A window already in the foreground has the
// user's attention: it is not flashed.
func (ww *winWindow) requestAttention() bool {
	if win32.GetForegroundWindow() == ww.hwnd {
		return true
	}
	win32.FlashWindowEx(ww.hwnd, win32.FLASHW_TRAY|win32.FLASHW_TIMERNOFG, 0, 0)
	return true
}

func (h winWin) hide() { h.call(h.ww.hide) }
func (h winWin) show() { h.call(h.ww.show) }
func (h winWin) activate(token string) (ok bool) {
	h.call(func() { ok = h.ww.activate(token) })
	return ok
}
func (h winWin) requestAttention() (ok bool) {
	h.call(func() { ok = h.ww.requestAttention() })
	return ok
}
func (h winWin) setKeepAbove(on bool) (ok bool) {
	h.call(func() { ok = h.ww.setKeepAbove(on) })
	return ok
}

// setShortcutCapture reports false: no menu bar takes keys first.
func (h winWin) setShortcutCapture(bool) bool { return false }
