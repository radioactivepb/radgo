package main

import (
	"fmt"
	"runtime"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

func init() { ownWindow = winOwnWindow }

var procSetThreadDpiAwarenessContext = win32.NewDLL("user32.dll").Proc("SetThreadDpiAwarenessContext")

// winOwnWindow opens a plain window filled with sRGB 153,102,51 and
// pumps its messages for half a second so it is drawn. The calling
// goroutine stays locked to its thread until the window is closed. The
// thread is made per monitor DPI aware first, as a radui program is, so
// Window takes its PrintWindow path on a scaled monitor too.
func winOwnWindow() (uintptr, func(), error) {
	runtime.LockOSThread()
	if procSetThreadDpiAwarenessContext.Find() == nil {
		if r, _, _ := procSetThreadDpiAwarenessContext.Call(^uintptr(3)); r == 0 { // PER_MONITOR_AWARE_V2
			procSetThreadDpiAwarenessContext.Call(^uintptr(2)) // PER_MONITOR_AWARE
		}
	}
	brush, err := win32.CreateSolidBrush(0x00336699) // COLORREF 0x00BBGGRR
	if err != nil {
		runtime.UnlockOSThread()
		return 0, nil, err
	}
	inst := win32.GetModuleHandle()
	class := fmt.Sprintf("qa2sysScreenshot%d", time.Now().UnixNano())
	wc := win32.WndClassEx{
		WndProc:    win32.NewWndProc(win32.DefWindowProc),
		Instance:   inst,
		Background: brush,
		ClassName:  win32.UTF16Ptr(class),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if _, err := win32.RegisterClassEx(&wc); err != nil {
		win32.DeleteObject(win32.HGDIOBJ(brush))
		runtime.UnlockOSThread()
		return 0, nil, err
	}
	const wsOverlappedWindow = 0x00CF0000
	hwnd, err := win32.CreateWindowEx(0, class, "qa2sys screenshot", wsOverlappedWindow|win32.WS_VISIBLE,
		200, 200, 400, 300, 0, 0, inst, 0)
	if err != nil {
		win32.UnregisterClass(class, inst)
		win32.DeleteObject(win32.HGDIOBJ(brush))
		runtime.UnlockOSThread()
		return 0, nil, err
	}
	var m win32.Msg
	for end := time.Now().Add(500 * time.Millisecond); time.Now().Before(end); {
		for win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
			win32.TranslateMessage(&m)
			win32.DispatchMessage(&m)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return uintptr(hwnd), func() {
		win32.DestroyWindow(hwnd)
		win32.UnregisterClass(class, inst)
		win32.DeleteObject(win32.HGDIOBJ(brush))
		runtime.UnlockOSThread()
	}, nil
}
