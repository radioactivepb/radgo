//go:build windows

package dock

import (
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/window"
)

// onMain runs f here: windows live on a thread of their own on Windows.
func onMain(f func()) { f() }

// contentAt returns the desktop point of x, y in w's content, in device
// pixels.
func contentAt(w *window.Window, x, y float64) [2]float64 {
	p := win32.ClientToScreen(win32.HWND(w.Native()), win32.Point{X: int32(x * w.Scale()), Y: int32(y * w.Scale())})
	return [2]float64{float64(p.X), float64(p.Y)}
}
