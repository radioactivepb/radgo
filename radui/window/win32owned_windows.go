//go:build windows

package window

import "git.radon.win/radon/radgo/radlib/sys/win32"

// Owned and modal windows on Windows (owned.go has the shared part).
//
// An owned window is created with its owner's HWND as hWndParent, the
// popup style of a dialog (caption, system menu and sizing border, no
// minimize or maximize box) and WS_EX_DLGMODALFRAME instead of
// WS_EX_APPWINDOW, so it stays above its owner and out of the task bar.
// It is sized at the owner's DPI and centered over the owner, so it
// starts on the owner's monitor with the right scale.
//
// A modal window disables its owner (EnableWindow) once shown, counted
// per owner for nested dialogs, and enables it again before it is
// hidden or destroyed: enabled after, Windows would activate another
// app's window instead of the owner. Everything here runs on the App's
// UI thread.
//
// A tool window (Options.ToolWindow) has the same style with
// WS_EX_TOOLWINDOW instead of WS_EX_DLGMODALFRAME: a small caption, and
// out of the task bar and Alt+Tab. It never disables its owner.
// Windows has no placement of its own for an owned popup window, so
// one without Options.Positioned is centered over its owner as a
// dialog is.

// ownedStyle is the window style of an owned window.
const ownedStyle = win32.WS_POPUP | win32.WS_CAPTION | win32.WS_SYSMENU | win32.WS_THICKFRAME

// ownedWin returns the winWindow behind w, or nil.
func ownedWin(w *Window) *winWindow {
	if w == nil {
		return nil
	}
	if h, ok := w.be.(winWin); ok {
		return h.ww
	}
	return nil
}

// winOwned is what an owned window keeps: its owner, whether it holds
// the owner disabled, and, on an owner, how many modal windows do.
type winOwned struct {
	owner   *winWindow
	holding bool
	modals  int
}

// ownedSetup readies ww's style for an owned window and returns the
// owner's HWND and DPI; 0, 0 when o has no owner.
func (ww *winWindow) ownedSetup(o Options) (owner win32.HWND, dpi uint32) {
	ow := ownedWin(o.Owner)
	if ow == nil || ow.destroyed {
		return 0, 0
	}
	ww.own.owner = ow
	ww.style, ww.exStyle = ownedStyle, win32.WS_EX_DLGMODALFRAME
	if o.ToolWindow {
		ww.exStyle = win32.WS_EX_TOOLWINDOW
	}
	return ow.hwnd, win32.GetDpiForWindow(ow.hwnd)
}

// ownedPlace returns the top left for a window of outer size w by h:
// centered over its owner's frame (its restored frame when the owner is
// minimized) and kept inside the work area of the owner's monitor, or
// CW_USEDEFAULT when not owned.
func (ww *winWindow) ownedPlace(w, h int32) (x, y int32) {
	if ww.own.owner == nil {
		return win32.CW_USEDEFAULT, win32.CW_USEDEFAULT
	}
	oh := ww.own.owner.hwnd
	r, err := win32.GetWindowRect(oh)
	if err != nil {
		return win32.CW_USEDEFAULT, win32.CW_USEDEFAULT
	}
	// MonitorFromWindow takes a minimized window's restored place.
	mi, miErr := win32.GetMonitorInfo(win32.MonitorFromWindow(oh, win32.MONITOR_DEFAULTTONEAREST))
	if win32.IsIconic(oh) { // its rectangle is far off screen
		if wp, err := win32.GetWindowPlacement(oh); err == nil {
			r = wp.NormalPos
			// In workspace coordinates (the work area's origin) for a
			// window without WS_EX_TOOLWINDOW, as owners are.
			if miErr == nil && win32.GetWindowLongPtr(oh, win32.GWL_EXSTYLE)&win32.WS_EX_TOOLWINDOW == 0 {
				dx, dy := mi.Work.Left-mi.Monitor.Left, mi.Work.Top-mi.Monitor.Top
				r.Left, r.Right, r.Top, r.Bottom = r.Left+dx, r.Right+dx, r.Top+dy, r.Bottom+dy
			}
		}
	}
	x, y = r.Left+(r.Width()-w)/2, r.Top+(r.Height()-h)/2
	if miErr == nil {
		wa := mi.Work
		x = max(min(x, wa.Right-w), wa.Left)
		y = max(min(y, wa.Bottom-h), wa.Top)
	}
	return x, y
}

// holdOwner disables a modal window's owner, after the window is shown.
func (ww *winWindow) holdOwner() {
	ow := ww.own.owner
	if ow == nil || !ww.w.modal || ww.own.holding {
		return
	}
	ww.own.holding = true
	ow.own.modals++
	if ow.own.modals == 1 && !ow.destroyed {
		win32.EnableWindow(ow.hwnd, false)
	}
}

// releaseOwner enables the owner again, before the window is hidden or
// destroyed.
func (ww *winWindow) releaseOwner() {
	ow := ww.own.owner
	if ow == nil || !ww.own.holding {
		return
	}
	ww.own.holding = false
	ow.own.modals--
	if ow.own.modals == 0 && !ow.destroyed && !ow.b.dialogHolds(ow) {
		win32.EnableWindow(ow.hwnd, true)
	}
}

// startScale returns the scale of the monitor that holds the start
// position x, y (Options.Positioned), in the units of Monitor.Bounds;
// ok is false when no monitor holds it.
func (b *winBackend) startScale(x, y int) (s float64, ok bool) {
	for _, m := range b.monitorList() {
		if m.Scale > 0 && rectHolds(m.Bounds, x, y) {
			return m.Scale, true
		}
	}
	return 0, false
}
