package window

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Tool windows (Options.ToolWindow) and the start position
// (Options.ScreenX, ScreenY and Positioned).
//
// A tool window is an owned window (owned.go) that is never modal and
// that each backend marks as a utility window instead of a dialog: see
// the backends' owned files. The start position is checked here, then
// each backend creates the window there before it is first shown; the
// Wayland backend ignores it.

// ToolWindow reports whether the window was opened with
// Options.ToolWindow and an Owner.
//
// Experimental: new in 0.3.
func (w *Window) ToolWindow() bool { return w.tool }

// placeStart keeps a start position (Options.Positioned) inside the
// work area of the monitor that holds it, or of the nearest monitor,
// as far as the content size allows; the frame around the content is
// not known yet.
func (a *App) placeStart(o Options) Options {
	if !o.Positioned {
		return o
	}
	o.ScreenX = max(min(o.ScreenX, maxScreenCoord), -maxScreenCoord)
	o.ScreenY = max(min(o.ScreenY, maxScreenCoord), -maxScreenCoord)
	ms, err := a.Monitors()
	if err != nil || len(ms) == 0 {
		return o
	}
	o.ScreenX, o.ScreenY = fitStart(ms, o.ScreenX, o.ScreenY, o.Width, o.Height)
	return o
}

// fitStart moves a w by h window at x, y into the work area of the
// monitor that holds x, y, or the nearest one.
func fitStart(ms []Monitor, x, y, w, h int) (int, int) {
	var wa gfx.Rect
	bestD := math.Inf(1)
	for _, m := range ms {
		r := m.WorkArea
		if r.Empty() {
			r = m.Bounds
		}
		if r.Empty() {
			continue
		}
		if d := rectDist(r, float64(x), float64(y)); d < bestD {
			wa, bestD = r, d
		}
	}
	if math.IsInf(bestD, 1) {
		return x, y
	}
	x0, y0 := int(math.Ceil(wa.X)), int(math.Ceil(wa.Y))
	x1, y1 := int(math.Floor(wa.X+wa.W)), int(math.Floor(wa.Y+wa.H))
	x = max(min(x, x1-w), x0)
	y = max(min(y, y1-h), y0)
	return x, y
}

// rectDist is how far x, y is outside r along both axes (0 inside).
func rectDist(r gfx.Rect, x, y float64) float64 {
	dx := max(r.X-x, 0, x-(r.X+r.W))
	dy := max(r.Y-y, 0, y-(r.Y+r.H))
	return dx + dy
}
