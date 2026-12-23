//go:build darwin

package dock

import (
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/window"
)

// contentAt returns the desktop point of x, y in w's content, from the
// top left of the main screen.
func contentAt(w *window.Window, x, y float64) [2]float64 {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	win := darwin.ID(w.Native()).Send("window")
	cr := win.SendRect("contentRectForFrameRect:", win.SendRect("frame"))
	main := darwin.Class("NSScreen").Send("screens").Send("objectAtIndex:", 0).SendRect("frame")
	return [2]float64{cr.Origin.X + x, main.Size.H - cr.Origin.Y - cr.Size.H + y}
}

// underPointer is Windows' only: macOS does not say here which window
// is under the pointer.
func underPointer() (desc, foreign string) { return "", "" }

// foreground is Windows' only too.
func foreground() string { return "" }

// keepInFront is Windows' only: no other program's window has come over
// the test's on a Mac.
func keepInFront(*window.Window) {}
