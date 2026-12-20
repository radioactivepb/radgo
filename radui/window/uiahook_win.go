package window

import "git.radon.win/radon/radgo/radui/internal/winhook"

// uiaHook gives the accessibility adapter (package a11y, through
// internal/winhook) the messages UI Automation needs from a top-level or
// popup window on Windows: WM_GETOBJECT, whose answer it returns when the hook
// handled it, and WM_DESTROY, which the hook only observes. Design:
// a11y/UIA_DESIGN.md, section 3. Kept free of Win32 so it is tested on
// every platform; globalProc (win32_windows.go) calls it.
func uiaHook(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case winhook.WM_GETOBJECT:
		return winhook.Call(hwnd, msg, wp, lp)
	case winhook.WM_DESTROY:
		winhook.Call(hwnd, msg, wp, lp) // the window still handles it
	}
	return 0, false
}
