package window

import (
	"math"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Top-level window position on Windows.
//
// ScreenPosition is GetWindowRect's top left (the frame, invisible
// resize border included) divided by the scale of the monitor nearest
// that point, the scale its Monitor.Bounds are divided by too.
// SetScreenPosition multiplies by the scale of the monitor the window
// is on now if its logical Bounds hold x, y, else of the first monitor
// whose Bounds do (else the window's own scale); with monitors of
// different scales the logical rectangles can overlap or leave gaps, so
// StateKeeper names the monitor instead (setScreenPositionOn). A value
// read back is put back at the same device pixel. Tests read positions on
// GitHub's runners and a real Windows 11 PC; SetScreenPosition runs only
// as a step of a drag test on the runners.

func (ww *winWindow) screenPosition() (x, y int, ok bool) {
	if ww.destroyed || ww.popup != nil {
		return 0, 0, false
	}
	r, err := win32.GetWindowRect(ww.hwnd)
	if err != nil {
		return 0, 0, false
	}
	s := ww.w.scale
	if ms, ok := monitorScale(win32.MonitorFromPoint(win32.Point{X: r.Left, Y: r.Top}, win32.MONITOR_DEFAULTTONEAREST)); ok {
		s = ms
	}
	return int(math.Round(float64(r.Left) / s)), int(math.Round(float64(r.Top) / s)), true
}

func (ww *winWindow) setScreenPosition(x, y int) bool {
	return ww.setScreenPositionScaled(x, y, ww.positionScale(x, y))
}

// setScreenPositionOn converts x, y with monitor m's scale: the caller
// knows which monitor the point is meant to be on.
func (ww *winWindow) setScreenPositionOn(x, y int, m Monitor) bool {
	if m.Scale <= 0 {
		return ww.setScreenPosition(x, y)
	}
	return ww.setScreenPositionScaled(x, y, m.Scale)
}

// positionScale returns the scale a logical x, y is converted with when
// no monitor is named. Logical monitor rectangles of different scales
// can overlap, so the monitor the window is on now is preferred when its
// Bounds hold the point (a small move stays on it); else the first
// monitor whose Bounds hold it; else the window's own scale.
func (ww *winWindow) positionScale(x, y int) float64 {
	if m, ok := ww.monitor(); ok && m.Scale > 0 && rectHolds(m.Bounds, x, y) {
		return m.Scale
	}
	for _, m := range ww.b.monitorList() {
		if m.Scale > 0 && rectHolds(m.Bounds, x, y) {
			return m.Scale
		}
	}
	return ww.w.scale
}

func (ww *winWindow) setScreenPositionScaled(x, y int, s float64) bool {
	if ww.destroyed || ww.popup != nil || ww.fullscreen || win32.IsZoomed(ww.hwnd) || win32.IsIconic(ww.hwnd) {
		return false
	}
	px, py := int32(math.Round(float64(x)*s)), int32(math.Round(float64(y)*s))
	err := win32.SetWindowPos(ww.hwnd, 0, px, py, 0, 0, win32.SWP_NOSIZE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
	ww.sync()
	return err == nil
}

func (h winWin) screenPosition() (x, y int, ok bool) {
	h.call(func() { x, y, ok = h.ww.screenPosition() })
	return x, y, ok
}

func (h winWin) setScreenPosition(x, y int) (ok bool) {
	h.call(func() { ok = h.ww.setScreenPosition(x, y) })
	return ok
}

func (h winWin) setScreenPositionOn(x, y int, m Monitor) (ok bool) {
	h.call(func() { ok = h.ww.setScreenPositionOn(x, y, m) })
	return ok
}

var (
	_ screenPositioner  = winWin{}
	_ monitorPositioner = winWin{}
)
