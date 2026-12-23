// Package win32 calls the Windows API without cgo: the parts of user32,
// gdi32, kernel32, imm32, dwmapi, comdlg32, shell32 and advapi32 that a
// windowing toolkit or a desktop application needs.
//
// Functions keep their Win32 names and argument order, take typed handles
// (HWND, HDC, ...) and structures with the Win32 layout, and return a
// syscall.Errno from GetLastError as their error where the API reports
// one. Strings are Go strings; the wrappers convert to and from UTF-16.
//
//	hinst := win32.GetModuleHandle()
//	proc := win32.NewWndProc(func(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
//		if msg == win32.WM_DESTROY {
//			win32.PostQuitMessage(0)
//			return 0
//		}
//		return win32.DefWindowProc(h, msg, wp, lp)
//	})
//	win32.RegisterClassEx(&win32.WndClassEx{WndProc: proc, Instance: hinst, ClassName: win32.UTF16Ptr("demo")})
//	hwnd, err := win32.CreateWindowEx(0, "demo", "Hello", win32.WS_OVERLAPPEDWINDOW|win32.WS_VISIBLE,
//		win32.CW_USEDEFAULT, win32.CW_USEDEFAULT, 640, 480, 0, 0, hinst, 0)
//
// # Loading
//
// DLLs are loaded on first use with LoadLibraryExW and
// LOAD_LIBRARY_SEARCH_SYSTEM32, so a DLL planted next to the program is
// never picked up. A function missing from the running Windows version
// (GetDpiForWindow before Windows 10 1607) makes its wrapper return
// ErrProcNotFound instead of panicking; Proc.Find reports it ahead of
// time.
//
// # Callbacks
//
// NewWndProc turns a Go function into a window procedure with
// syscall.NewCallback. Windows calls it on the thread that created the
// window, inside DispatchMessage or another call into user32, so a
// program that owns windows locks its goroutine to the OS thread
// (runtime.LockOSThread) for as long as they exist. Callbacks are never
// freed (a limit of syscall.NewCallback, which allows about 2000), so
// create one per window class, not per window.
//
// # Types and constants
//
// Structures, handle types and constants are defined on every platform,
// so code that builds messages or lays out structures can be tested off
// Windows; the functions exist only on Windows.
//
// # Status
//
// Experimental: written to the Win32 documentation, with structure sizes
// checked against the Windows SDK for 386 and amd64, run under Wine 9,
// and tested on GitHub's Windows machines.
package win32
