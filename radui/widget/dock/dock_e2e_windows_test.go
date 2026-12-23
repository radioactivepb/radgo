//go:build windows

package dock

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/window"
)

// onMain runs f here: windows live on a thread of their own on Windows.
func onMain(f func()) { f() }

// TestWinDockFloatTabDragBusyE2E is TestWinDockFloatTabDragE2E with an
// app that is busy from before the pointer leaves the floating window
// until after the button is up, as on a slow machine: the window takes the
// move out and the release together, and the drop still lands (#172).
func TestWinDockFloatTabDragBusyE2E(t *testing.T) { floatTabDragE2E(t, 2*time.Second) }

// contentAt returns the desktop point of x, y in w's content, in device
// pixels.
func contentAt(w *window.Window, x, y float64) [2]float64 {
	p := win32.ClientToScreen(win32.HWND(w.Native()), win32.Point{X: int32(x * w.Scale()), Y: int32(y * w.Scale())})
	return [2]float64{float64(p.X), float64(p.Y)}
}

// keepInFront puts w above all windows that are not topmost themselves,
// once the app polls: the window's thread runs only then, so waiting for
// it here would never end.
func keepInFront(w *window.Window) {
	const asyncWindowPos = 0x4000 // SWP_ASYNCWINDOWPOS
	win32.SetWindowPos(win32.HWND(w.Native()), win32.HWND_TOPMOST, 0, 0, 0, 0,
		win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE|asyncWindowPos)
}

var (
	user32Under        = win32.NewDLL("user32.dll")
	procWindowFrom     = user32Under.Proc("WindowFromPoint")
	procGetAncestor    = user32Under.Proc("GetAncestor")
	procGetClassName   = user32Under.Proc("GetClassNameW")
	procGetWindowText  = user32Under.Proc("InternalGetWindowText") // unlike GetWindowText it does not wait for the window's thread
	procGetWindowOwner = user32Under.Proc("GetWindowThreadProcessId")
	procOpenProcess    = win32.NewDLL("kernel32.dll").Proc("OpenProcess")
)

// underPointer describes the window under the pointer and the
// foreground window. foreign is the description of the window under the
// pointer when another process owns it, and else "". It asks no window's
// thread, so a busy app does not hold up the release.
func underPointer() (desc, foreign string) {
	p, err := win32.GetCursorPos()
	if err != nil {
		return fmt.Sprintf("GetCursorPos: %v", err), ""
	}
	var h uintptr
	if unsafe.Sizeof(uintptr(0)) == 4 { // POINT by value: two words
		h, _, _ = procWindowFrom.Call(uintptr(p.X), uintptr(p.Y))
	} else {
		h, _, _ = procWindowFrom.Call(uintptr(uint64(uint32(p.X)) | uint64(uint32(p.Y))<<32))
	}
	const gaRoot = 2
	if root, _, _ := procGetAncestor.Call(h, gaRoot); root != 0 {
		h = root
	}
	at, pid := describeWindow(win32.HWND(h))
	front, _ := describeWindow(win32.GetForegroundWindow())
	desc = fmt.Sprintf("pointer at %d,%d on %s; foreground %s", p.X, p.Y, at, front)
	if h != 0 && pid != uint32(os.Getpid()) {
		foreign = at
	}
	return desc, foreign
}

// foreground describes the foreground window when another process owns it,
// and is "" else.
func foreground() string {
	h := win32.GetForegroundWindow()
	if desc, pid := describeWindow(h); h != 0 && pid != uint32(os.Getpid()) {
		return desc
	}
	return ""
}

// describeWindow names h by class, title and process.
func describeWindow(h win32.HWND) (string, uint32) {
	if h == 0 {
		return "no window", 0
	}
	text := func(p *win32.Proc) string {
		var buf [256]uint16
		n, _, _ := p.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		return syscall.UTF16ToString(buf[:min(int(n), len(buf))])
	}
	var pid uint32
	procGetWindowOwner.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
	exe := "?"
	if ph, _, _ := procOpenProcess.Call(win32.PROCESS_QUERY_LIMITED_INFORMATION, 0, uintptr(pid)); ph != 0 {
		if path, err := win32.QueryFullProcessImageName(win32.Handle(ph), 0); err == nil {
			exe = filepath.Base(path)
		}
		win32.CloseHandle(win32.Handle(ph))
	}
	return fmt.Sprintf("window class %q, title %q, process %d (%s)",
		text(procGetClassName), text(procGetWindowText), pid, exe), pid
}
