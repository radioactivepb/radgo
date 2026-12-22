//go:build windows

package testutil

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	user32Mouse      = win32.NewDLL("user32.dll")
	procSetCursorPos = user32Mouse.Proc("SetCursorPos")
	procMouseEvent   = user32Mouse.Proc("mouse_event")
	procOpenInput    = user32Mouse.Proc("OpenInputDesktop")
	procCloseDesktop = user32Mouse.Proc("CloseDesktop")
)

// NeedMouse skips t when the session has no desktop that takes input.
func NeedMouse(t *testing.T) {
	t.Helper()
	const desktopReadObjects = 1
	h, _, err := procOpenInput.Call(0, 0, desktopReadObjects)
	if h == 0 {
		t.Skipf("no interactive desktop in this session (OpenInputDesktop: %v)", err)
	}
	procCloseDesktop.Call(h)
}

// PostMouse moves the real pointer to desktop point x, y, in device
// pixels, and presses or releases the left button there.
func PostMouse(typ MouseType, x, y float64) {
	procSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y)))
	const leftDown, leftUp = 0x0002, 0x0004 // MOUSEEVENTF_LEFTDOWN, MOUSEEVENTF_LEFTUP
	switch typ {
	case MouseDown:
		procMouseEvent.Call(leftDown, 0, 0, 0, 0)
	case MouseUp:
		procMouseEvent.Call(leftUp, 0, 0, 0, 0)
	}
}
