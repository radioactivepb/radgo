//go:build windows

package win32_test

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// A window with its own message loop. The window procedure ends the
// loop when the window is closed.
func Example_window() {
	runtime.LockOSThread() // windows belong to the thread that made them
	inst := win32.GetModuleHandle()
	class, _ := syscall.UTF16PtrFromString("example")
	proc := func(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
		if msg == win32.WM_DESTROY {
			win32.PostQuitMessage(0)
			return 0
		}
		return win32.DefWindowProc(h, msg, wp, lp)
	}
	wc := win32.WndClassEx{WndProc: win32.NewWndProc(proc), Instance: inst, ClassName: class}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if _, err := win32.RegisterClassEx(&wc); err != nil {
		fmt.Println(err)
		return
	}
	hwnd, err := win32.CreateWindowEx(0, "example", "Example", win32.WS_OVERLAPPEDWINDOW,
		win32.CW_USEDEFAULT, win32.CW_USEDEFAULT, 640, 480, 0, 0, inst, 0)
	if err != nil {
		fmt.Println(err)
		return
	}
	win32.ShowWindow(hwnd, win32.SW_SHOWNORMAL)
	var m win32.Msg
	for {
		if ok, err := win32.GetMessage(&m, 0, 0, 0); !ok || err != nil {
			break
		}
		win32.TranslateMessage(&m)
		win32.DispatchMessage(&m)
	}
}

// Copying text to the clipboard and reading it back. A zero owner is
// allowed for programs without a window.
func ExampleSetClipboardText() {
	if err := win32.SetClipboardText(0, "hello"); err != nil {
		fmt.Println(err)
		return
	}
	text, ok, err := win32.ClipboardText(0)
	fmt.Println(text, ok, err)
}
