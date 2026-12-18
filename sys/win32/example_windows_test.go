//go:build windows

package win32_test

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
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

// A notification area icon on an existing window h, with a balloon, and
// a popup menu shown at the cursor. Events for the icon arrive at h as
// WM_APP+1 with the NIN_ or WM_ event in LOWORD(lParam).
func Example_notifyIcon() {
	var h win32.HWND // a window of this thread
	icon, _ := win32.LoadIcon(0, win32.MakeIntResource(win32.IDI_APPLICATION))
	n := win32.NotifyIconData{Wnd: h, ID: 1, Flags: win32.NIF_MESSAGE | win32.NIF_ICON | win32.NIF_TIP | win32.NIF_SHOWTIP | win32.NIF_INFO,
		CallbackMessage: win32.WM_APP + 1, Icon: icon}
	n.SetTip("Example")
	n.SetInfoTitle("Download finished")
	n.SetInfo("report.pdf is ready")
	if err := win32.Shell_NotifyIcon(win32.NIM_ADD, &n); err != nil {
		fmt.Println("no notification area:", err)
		return
	}
	defer win32.Shell_NotifyIcon(win32.NIM_DELETE, &win32.NotifyIconData{Wnd: h, ID: 1})
	n.TimeoutOrVersion = win32.NOTIFYICON_VERSION_4
	win32.Shell_NotifyIcon(win32.NIM_SETVERSION, &n)

	m, _ := win32.CreatePopupMenu()
	defer win32.DestroyMenu(m)
	win32.AppendMenu(m, win32.MF_STRING, 1, "&Open")
	win32.AppendMenu(m, win32.MF_SEPARATOR, 0, "")
	win32.AppendMenu(m, win32.MF_STRING, 2, "E&xit")
	p, _ := win32.GetCursorPos()
	win32.SetForegroundWindow(h)
	id, _ := win32.TrackPopupMenuEx(m, win32.TPM_RIGHTBUTTON|win32.TPM_RETURNCMD, p.X, p.Y, h)
	win32.PostMessage(h, win32.WM_NULL, 0, 0)
	fmt.Println("chosen:", id)
}
