//go:build darwin

package testutil

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// MouseType is a CGEventType of PostMouse.
type MouseType uintptr

// The events PostMouse posts.
const (
	MouseDown MouseType = 1 // kCGEventLeftMouseDown
	MouseUp   MouseType = 2 // kCGEventLeftMouseUp
	MouseMove MouseType = 5 // kCGEventMouseMoved
	MouseDrag MouseType = 6 // kCGEventLeftMouseDragged
)

// NeedMouse skips t when the system does not let this process post
// mouse events (Privacy & Security, Accessibility). The end-to-end drag
// tests need them: AppKit's drag sessions follow the window server's
// pointer, which NSEvents posted to the app do not move.
func NeedMouse(t *testing.T) {
	t.Helper()
	if err := darwin.Load(); err != nil {
		t.Skip(err)
	}
	fn := darwin.Func("CGPreflightPostEventAccess")
	if fn == 0 {
		t.Skip("no CGPreflightPostEventAccess")
	}
	if ffi.Call(fn)&0xff == 0 {
		t.Skip("this process may not post mouse events (CGPreflightPostEventAccess)")
	}
}

// PostMouse posts a mouse event of the left button at desktop point x,
// y (from the top left of the main screen, in points), as the mouse
// itself would. It moves the real pointer.
func PostMouse(typ MouseType, x, y float64) {
	const (
		hidEventTap = 0 // kCGHIDEventTap
		clickState  = 1 // kCGMouseEventClickState
	)
	var f ffi.Frame
	f.Int(0).Int(uintptr(typ)).Float(x).Float(y).Int(0)
	if err := f.Call(darwin.Func("CGEventCreateMouseEvent")); err != nil || f.R0 == 0 {
		return
	}
	ev := f.R0
	if typ != MouseMove {
		ffi.Call(darwin.Func("CGEventSetIntegerValueField"), ev, clickState, 1)
	}
	ffi.Call(darwin.Func("CGEventPost"), hidEventTap, ev)
	darwin.CFRelease(ev)
}

// DragMouse presses at the first of points, moves through the others in
// small steps, rests at the last one and releases there. After each
// event it calls pump, which runs the app's loop for about d.
func DragMouse(pump func(d time.Duration), points ...[2]float64) {
	const step = 20 * time.Millisecond
	p := points[0]
	PostMouse(MouseMove, p[0], p[1])
	pump(5 * step)
	PostMouse(MouseDown, p[0], p[1])
	pump(5 * step)
	for _, q := range points[1:] {
		const n = 15
		for k := 1.0; k <= n; k++ {
			PostMouse(MouseDrag, p[0]+(q[0]-p[0])*k/n, p[1]+(q[1]-p[1])*k/n)
			pump(step)
		}
		p = q
	}
	// The target answers a drag after it has seen it, so give AppKit
	// time to ask again.
	for i := range 10 {
		PostMouse(MouseDrag, p[0]+float64(i%2), p[1])
		pump(2 * step)
	}
	PostMouse(MouseUp, p[0], p[1])
	pump(5 * step)
}
