//go:build darwin

package testutil

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// cgEvent is the CGEventType of each MouseType.
var cgEvent = map[MouseType]uintptr{MouseMove: 5, MouseDown: 1, MouseDrag: 6, MouseUp: 2}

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
// itself would, with no modifier key down. It moves the real pointer.
func PostMouse(typ MouseType, x, y float64) {
	const (
		hidEventTap = 0 // kCGHIDEventTap
		clickState  = 1 // kCGMouseEventClickState
	)
	var f ffi.Frame
	f.Int(0).Int(cgEvent[typ]).Float(x).Float(y).Int(0)
	if err := f.Call(darwin.Func("CGEventCreateMouseEvent")); err != nil || f.R0 == 0 {
		return
	}
	ev := f.R0
	// A new event has the modifiers of the last key event posted, which may
	// be another test's.
	ffi.Call(darwin.Func("CGEventSetFlags"), ev, 0)
	if typ != MouseMove {
		ffi.Call(darwin.Func("CGEventSetIntegerValueField"), ev, clickState, 1)
	}
	ffi.Call(darwin.Func("CGEventPost"), hidEventTap, ev)
	darwin.CFRelease(ev)
}
