//go:build windows

package window

import (
	"fmt"
	"time"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// Windows popups are layered WS_POPUP windows owned by their parent
// window (so they stay above it, hide with it and are destroyed with
// it), drawn from the same DIB section as other windows through
// UpdateLayeredWindow, which takes the premultiplied per-pixel alpha the
// shadow margin needs. Windows does not place them, so placeDevice does
// what a Wayland compositor would, against the work area of the monitor
// under the anchor, at that monitor's scale.
//
// They never activate (WS_EX_NOACTIVATE, MA_NOACTIVATE), so the
// keyboard stays with the top-level window, as on macOS. They are not
// WS_EX_TOPMOST: an owned window is always above its owner, and topmost
// would keep a popup over other apps after a switch. Placing them in the
// work area keeps them clear of the (topmost) task bar.
//
// Dismissal: a popup gets a CloseEvent, and is hidden at once, when it
// grabs (PopupOptions.Grab) and its top-level window loses activation
// (WM_ACTIVATE) or the app stops being the active app (WM_ACTIVATEAPP),
// which is what a click on another window, the desktop or the task bar
// does; and, grabbing or not, when its top-level
// window moves, resizes or is clicked outside its content (title bar,
// frame), since the popup would no longer sit at its anchor.
// Clicks inside the app's own content reach the app, which closes its
// menus itself. This follows the activation state instead of using a
// global low-level mouse hook (WH_MOUSE_LL), which sees every click on
// the desktop but is dropped silently by Windows when the app is slow
// to answer, and instead of SetCapture, which would send the pointer
// over the top-level window to the popup and break hover between
// menu and window and the button capture the backend already uses.
// What it cannot do is swallow the outside click: the other app gets
// it, as it does with most Windows apps' own popups.

const swParentOpening = 3 // WM_SHOWWINDOW's lParam: the owner is restored

// popupState is a popup window's part of a winWindow.
type popupState struct {
	parent  *winWindow // the owner: the top-level window or a popup
	top     *winWindow // the top-level window
	margin  int
	grab    bool
	shown   bool
	hidden  bool // dismissed: hidden until it is closed
	x, y    int32
	sizeSet bool    // a ResizeEvent reported the size
	scale   float64 // the scale last reported
}

// popupProc handles a popup's own messages before the window's.
type popupProc struct{ ww *winWindow }

// popupParent returns the backend window of a popup's parent. Window.be
// holds the winWin handle (winapp_windows.go), not the *winWindow, so
// asserting *winWindow would never match and every NewPopup would fall
// back to ErrNoPopups without a word (TestPopupParent guards this).
func popupParent(parent *Window) (*winWindow, bool) {
	if parent == nil {
		return nil, false
	}
	h, ok := parent.be.(winWin)
	if !ok || h.ww == nil {
		return nil, false
	}
	return h.ww, true
}

// newPopup runs on the UI thread (winApp.newPopup): the popup is owned
// by pw, and Windows requires an owned window on its owner's thread.
func (b *winBackend) newPopup(w *Window, pw *winWindow, o PopupOptions) (*winWindow, error) {
	if pw.destroyed {
		return nil, ErrNoPopups
	}
	top := pw
	if pw.popup != nil {
		top = pw.popup.top
	}
	ww := &winWindow{b: b, w: w, style: win32.WS_POPUP, interval: pw.interval,
		popup: &popupState{parent: pw, top: top, margin: o.Margin, grab: o.Grab, scale: w.scale}}
	ex := uint32(win32.WS_EX_LAYERED | win32.WS_EX_NOACTIVATE | win32.WS_EX_TOOLWINDOW)
	if o.Passive {
		ex |= win32.WS_EX_TRANSPARENT // with WS_EX_LAYERED: input falls through
	}
	pl := ww.placement(o)
	h, err := createWindow(&popupProc{ww}, func(tok uintptr) (win32.HWND, error) {
		return win32.CreateWindowEx(ex, className, "", ww.style,
			int32(pl.X), int32(pl.Y), int32(pl.W), int32(pl.H), pw.hwnd, 0, b.inst, tok)
	})
	if err != nil {
		return nil, fmt.Errorf("window: popup CreateWindowEx: %w", err)
	}
	ww.hwnd = h
	b.windows = append(b.windows, ww)
	ww.apply(o, pl)
	w.frameReady = true
	return ww, nil
}

// placement works out where a popup for o goes.
func (ww *winWindow) placement(o PopupOptions) devicePopup {
	ps := ww.popup
	topW := ps.top.w
	origin := win32.ClientToScreen(ps.top.hwnd, win32.Point{})
	org := gfx.Point{X: float64(origin.X), Y: float64(origin.Y)}
	parent := gfx.Rect{W: float64(topW.width), H: float64(topW.height)}
	if pp := ps.parent.popup; pp != nil {
		px, py := ps.parent.w.Position()
		m := float64(pp.margin)
		parent = gfx.Rect{X: float64(px) + m, Y: float64(py) + m,
			W: float64(ps.parent.w.width) - 2*m, H: float64(ps.parent.w.height) - 2*m}
	}
	a := clipAnchor(o.Anchor, parent)
	var anchor gfx.Rect
	if pp := ps.parent.popup; pp != nil {
		// A submenu: widget gives its anchor as the parent popup's
		// Position plus an offset in the parent's own units, which the
		// parent draws at its monitor's scale, not the top-level's.
		px, py := ps.parent.w.Position()
		anchor = anchorThroughPopup(a, gfx.Point{X: float64(px), Y: float64(py)},
			gfx.Point{X: float64(pp.x), Y: float64(pp.y)}, ps.parent.w.scale)
	} else {
		anchor = anchorToDevice(a, org, topW.scale)
	}
	// The monitor under the anchor's middle decides the work area and
	// the scale; MonitorFromWindow (the top-level's) when that fails.
	mon := win32.MonitorFromPoint(win32.Point{X: int32(anchor.X + anchor.W/2), Y: int32(anchor.Y + anchor.H/2)},
		win32.MONITOR_DEFAULTTONEAREST)
	if mon == 0 {
		mon = win32.MonitorFromWindow(ps.top.hwnd, win32.MONITOR_DEFAULTTONEAREST)
	}
	work := gfx.Rect{X: -1e6, Y: -1e6, W: 2e6, H: 2e6}
	if mi, err := win32.GetMonitorInfo(mon); err == nil {
		r := mi.Work
		work = gfx.Rect{X: float64(r.Left), Y: float64(r.Top), W: float64(r.Width()), H: float64(r.Height())}
	}
	scale := topW.scale
	if s, ok := monitorScale(mon); ok {
		scale = s
	}
	ww.w.scale = scale // read back by apply, which reports a change
	return placeDevice(anchor, o, scale, work, org, topW.scale)
}

// apply records a placement: the window moves on the next present (or
// at once when only its position changed), Position and the size are
// reported.
func (ww *winWindow) apply(o PopupOptions, pl devicePopup) {
	ps, w := ww.popup, ww.w
	if ps.shown && !ps.hidden && pl.W == ww.fbW && pl.H == ww.fbH {
		_ = win32.SetWindowPos(ww.hwnd, 0, int32(pl.X), int32(pl.Y), 0, 0,
			win32.SWP_NOSIZE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE|win32.SWP_NOOWNERZORDER)
	}
	ps.x, ps.y = int32(pl.X), int32(pl.Y)
	if ps.scale != w.scale {
		ps.scale, ps.sizeSet = w.scale, false
		w.app.push(ScaleEvent{w, w.scale})
	}
	w.setPosition(pl.LX, pl.LY)
	if nw, nh := o.Width+2*o.Margin, o.Height+2*o.Margin; nw != w.width || nh != w.height || !ps.sizeSet {
		ps.sizeSet = true
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		w.app.push(ResizeEvent{w, nw, nh, fw, fh})
	}
	w.frameReady = true
}

func (ww *winWindow) reposition(o PopupOptions) bool {
	if ww.popup == nil || ww.destroyed {
		return false
	}
	ww.apply(o, ww.placement(o))
	return true
}

// presentPopup shows the framebuffer, with its alpha, at the popup's
// place.
func (ww *winWindow) presentPopup() error {
	// framebuffer flushes GDI when it reuses the DIB; a new DIB has
	// nothing pending.
	if _, err := ww.framebuffer(); err != nil {
		return err
	}
	ps := ww.popup
	if !ps.hidden {
		sdc := win32.GetDC(0)
		dst := win32.Point{X: ps.x, Y: ps.y}
		size := win32.Size{CX: int32(ww.fbW), CY: int32(ww.fbH)}
		blend := win32.BlendFunction{BlendOp: win32.AC_SRC_OVER, SourceConstantAlpha: 255, AlphaFormat: win32.AC_SRC_ALPHA}
		err := win32.UpdateLayeredWindow(ww.hwnd, sdc, &dst, &size, ww.memDC, &win32.Point{}, 0, &blend, win32.ULW_ALPHA)
		win32.ReleaseDC(0, sdc)
		if err != nil {
			return fmt.Errorf("window: UpdateLayeredWindow: %w", err)
		}
		if !ps.shown {
			ps.shown = true
			win32.ShowWindow(ww.hwnd, win32.SW_SHOWNOACTIVATE)
		}
	}
	ww.presented = true
	if !ww.frameWait {
		ww.frameWait = true
		ww.nextFrame = time.Now().Add(ww.interval)
	}
	return nil
}

// dismiss hides a popup and tells the app the desktop closed it.
func (ww *winWindow) dismiss() {
	ps := ww.popup
	if ps == nil || ps.hidden || ww.destroyed {
		return
	}
	ps.hidden = true
	win32.ShowWindow(ww.hwnd, win32.SW_HIDE)
	ww.b.app.push(CloseEvent{ww.w})
}

// dismissPopups dismisses the popups of the top-level window top: every
// one, or only the grabbing ones when grabOnly is set.
func (b *winBackend) dismissPopups(top *winWindow, grabOnly bool) {
	for _, x := range b.windows {
		if x.popup != nil && x.popup.top == top && (x.popup.grab || !grabOnly) {
			x.dismiss()
		}
	}
}

// watchPopups sees a window's messages before it does, to dismiss the
// popups of a top-level window that moves, resizes, is clicked outside
// its content or loses activation (popupDismissal).
func watchPopups(mh msgHandler, msg uint32, wp uintptr) {
	ww, ok := mh.(*winWindow)
	if !ok || ww.popup != nil {
		return
	}
	if all, grab := popupDismissal(msg, wp); all || grab {
		ww.b.dismissPopups(ww, !all)
	}
}

func (p *popupProc) handle(h win32.HWND, msg uint32, wp, lp uintptr) (uintptr, bool) {
	ww := p.ww
	switch msg {
	case win32.WM_MOUSEACTIVATE:
		return win32.MA_NOACTIVATE, true
	case win32.WM_ACTIVATEAPP:
		if wp == 0 && ww.popup.grab { // another app became active
			ww.dismiss()
		}
		return 0, true
	case win32.WM_SHOWWINDOW:
		// When the owner is restored, Windows re-shows the popups it
		// hid on minimize; a dismissed popup must stay hidden.
		if ww.popup.hidden && lp == swParentOpening {
			return 0, true
		}
	case win32.WM_SIZE, win32.WM_DPICHANGED, win32.WM_GETMINMAXINFO:
		// The popup's size and scale come from placement, not from the
		// window: keep the top-level window's handling away.
		return 0, true
	}
	return ww.handle(h, msg, wp, lp)
}

// GetDpiForMonitor (shcore.dll, Windows 8.1) is not in radlib's win32.
var procGetDpiForMonitor = win32.NewDLL("shcore.dll").Proc("GetDpiForMonitor")

// monitorScale returns a monitor's effective DPI as a scale.
func monitorScale(m win32.HMONITOR) (float64, bool) {
	const mdtEffectiveDPI = 0
	var x, y uint32
	// r is an HRESULT, negative on failure; a missing proc leaves x at 0.
	r, _, _ := procGetDpiForMonitor.Call(uintptr(m), mdtEffectiveDPI,
		uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y)))
	if int32(r) < 0 || x == 0 {
		return 0, false
	}
	return float64(x) / 96, true
}
