package window

import (
	"math"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Top-level window position on macOS.
//
// AppKit's screen coordinates have their origin at the bottom left of
// the primary screen with y up; Monitor.Bounds flips them to a top-left
// origin (cocoamonitor_darwin.go), and so do these. ScreenPosition is the
// top left of the window's frame (title bar included);
// SetScreenPosition is setFrameTopLeftPoint:, which AppKit may adjust to
// keep the title bar below the menu bar. The owned-window tests read
// ScreenPosition, on GitHub's runners and a real Mac; SetScreenPosition
// is untested.

// primaryScreenHeight returns the height of the primary screen (the
// first of +[NSScreen screens]), or false when there is none.
func primaryScreenHeight() (float64, bool) {
	screens := darwin.Class("NSScreen").Send("screens")
	if screens == 0 || screens.SendUint("count") == 0 {
		return 0, false
	}
	return screens.Send("objectAtIndex:", 0).SendRect("frame").Size.H, true
}

func (cw *cocoaWindow) screenPosition() (x, y int, ok bool) {
	if cw.parent != nil {
		return 0, 0, false
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	ph, ok := primaryScreenHeight()
	if !ok {
		return 0, 0, false
	}
	fr := cw.win.SendRect("frame")
	return int(math.Round(fr.Origin.X)), int(math.Round(ph - (fr.Origin.Y + fr.Size.H))), true
}

func (cw *cocoaWindow) setScreenPosition(x, y int) bool {
	if cw.parent != nil || cw.asSheet || cw.fullOrZoomed() {
		return false
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	ph, ok := primaryScreenHeight()
	if !ok {
		return false
	}
	cw.win.Send("setFrameTopLeftPoint:", darwin.Point{X: float64(x), Y: ph - float64(y)})
	cw.sync()
	return true
}

var _ screenPositioner = (*cocoaWindow)(nil)
