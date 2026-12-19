package window

import (
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/screenpos"
)

// Top-level window position on the desktop.
//
// Position (popup.go) is a popup's place in its top-level window's
// content and is 0, 0 for a top-level window; package widget relies on
// that. A top-level window's place on the desktop is ScreenPosition and
// SetScreenPosition. Backends that can tell or move a window's position
// implement screenPositioner; Wayland's does not, since no Wayland
// protocol lets an ordinary client learn or choose where its window is.

// screenPositioner is a windowBackend that knows and sets a top-level
// window's position on the desktop, in the units of Monitor.Bounds.
type screenPositioner interface {
	screenPosition() (x, y int, ok bool)
	setScreenPosition(x, y int) bool
}

// maxScreenCoord bounds the coordinates SetScreenPosition takes, well
// inside every platform's range (X11's is 16 bits of device pixels).
const maxScreenCoord = 1 << 14

// ScreenPosition returns the top left of a top-level window's frame
// (its title bar and borders included, where the window manager draws
// them) in the desktop coordinates Monitor.Bounds uses: logical units,
// device pixels divided by the scale on X11 and Windows (the scale of
// the monitor at that point on Windows), points from the top left of
// the primary screen on macOS.
//
// ok is false for a popup (see Position), a closed or hidden window,
// and on Wayland, where a client cannot learn where its window is.
//
// A window manager that adds an invisible border to frames (Windows 10
// and later, for the resize border) includes it, so a window at the
// left edge of a monitor may report a slightly negative x. Pass the
// value back to SetScreenPosition unchanged to put the window back.
//
// Experimental: checked on X11 (Xvfb without a window manager); the
// Windows and macOS code builds but is untested on real machines, as is
// X11 under a reparenting window manager.
func (w *Window) ScreenPosition() (x, y int, ok bool) {
	if w.closed || w.parent != nil || w.hidden || w.be == nil {
		return 0, 0, false
	}
	sp, has := w.be.(screenPositioner)
	if !has {
		return 0, 0, false
	}
	return sp.screenPosition()
}

// SetScreenPosition asks for the top left of a top-level window's frame
// to move to x, y in the coordinates ScreenPosition uses. It is a
// request: the window manager may place the window elsewhere or keep
// it on screen. It returns false, doing nothing, for a popup (see
// Reposition), a closed or hidden window, a window that is maximized,
// fullscreen or minimized, coordinates beyond ±16384, and on Wayland,
// where window placement is up to the compositor alone.
//
// On Windows, monitors of different scales have logical Bounds that can
// overlap or leave gaps; x, y is converted with the scale of the monitor
// the window is on now when that monitor's Bounds hold it, else with the
// first monitor's whose Bounds do.
//
// Package widget's StateKeeper uses it to put a window back where it
// was, naming the monitor; most apps should leave window placement to
// the desktop.
//
// Experimental: see ScreenPosition.
func (w *Window) SetScreenPosition(x, y int) bool {
	sp := w.screenPositionerFor(x, y)
	return sp != nil && sp.setScreenPosition(x, y)
}

// setScreenPositionOn is SetScreenPosition for a position meant to be on
// monitor m (one of App.Monitors). On Windows, where each monitor's
// Bounds are its device pixels divided by its own scale, the logical
// rectangles of monitors with different scales can overlap or leave
// gaps, so x, y alone may name a point on the wrong monitor; m says
// which scale to convert with. Elsewhere it is SetScreenPosition.
// Package widget's StateKeeper calls it through internal/screenpos.
func (w *Window) setScreenPositionOn(x, y int, m Monitor) bool {
	sp := w.screenPositionerFor(x, y)
	if sp == nil {
		return false
	}
	if mp, ok := sp.(monitorPositioner); ok {
		return mp.setScreenPositionOn(x, y, m)
	}
	return sp.setScreenPosition(x, y)
}

// screenPositionerFor returns w's backend as a screenPositioner when
// SetScreenPosition may move w to x, y, else nil.
func (w *Window) screenPositionerFor(x, y int) screenPositioner {
	if w.closed || w.parent != nil || w.hidden || w.be == nil {
		return nil
	}
	if st := w.state; st.Maximized || st.Fullscreen || st.Minimized {
		return nil
	}
	if x < -maxScreenCoord || x > maxScreenCoord || y < -maxScreenCoord || y > maxScreenCoord {
		return nil
	}
	sp, _ := w.be.(screenPositioner)
	return sp
}

// monitorPositioner is a screenPositioner whose logical coordinates
// depend on the monitor they are on (Windows).
type monitorPositioner interface {
	setScreenPositionOn(x, y int, m Monitor) bool
}

func init() {
	screenpos.SetOn = func(w, m any, x, y int) bool {
		win, ok := w.(*Window)
		mon, ok2 := m.(Monitor)
		return ok && ok2 && win.setScreenPositionOn(x, y, mon)
	}
}

// rectHolds reports whether x, y lies in r, its right and bottom edges
// excluded.
func rectHolds(r gfx.Rect, x, y int) bool {
	fx, fy := float64(x), float64(y)
	return fx >= r.X && fy >= r.Y && fx < r.X+r.W && fy < r.Y+r.H
}
