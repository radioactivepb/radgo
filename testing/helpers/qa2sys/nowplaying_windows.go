//go:build windows

package main

import (
	"runtime"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// openTestWindow opens a small visible window, with its own message
// loop on a locked thread, and returns its handle (0 on failure).
func openTestWindow() uintptr {
	res := make(chan uintptr, 1)
	go func() {
		runtime.LockOSThread()
		inst := win32.GetModuleHandle()
		proc := func(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
			return win32.DefWindowProc(h, msg, wp, lp)
		}
		wc := win32.WndClassEx{WndProc: win32.NewWndProc(proc), Instance: inst, ClassName: win32.UTF16Ptr("qa2sysNowPlaying")}
		wc.Size = uint32(unsafe.Sizeof(wc))
		win32.RegisterClassEx(&wc)
		hwnd, err := win32.CreateWindowEx(0, "qa2sysNowPlaying", "qa2sys now playing", win32.WS_OVERLAPPEDWINDOW|win32.WS_VISIBLE,
			win32.CW_USEDEFAULT, win32.CW_USEDEFAULT, 360, 160, 0, 0, inst, 0)
		if err != nil {
			res <- 0
			return
		}
		res <- uintptr(hwnd)
		var m win32.Msg
		for {
			if ok, err := win32.GetMessage(&m, 0, 0, 0); !ok || err != nil {
				return
			}
			win32.TranslateMessage(&m)
			win32.DispatchMessage(&m)
		}
	}()
	return <-res
}

// runMainLoop is for macOS only.
func runMainLoop(func()) bool { return false }
