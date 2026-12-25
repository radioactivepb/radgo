package window

import "git.radon.win/radon/radgo/radui/internal/winhook"

// uiaHook gives the accessibility adapter (package a11y, through
// internal/winhook) the messages UI Automation needs from a top-level or
// popup window on Windows: WM_GETOBJECT, whose answer it returns when the hook
// handled it, and WM_DESTROY, which the hook only observes. Design:
// a11y/UIA_DESIGN.md, section 3. Kept free of Win32 so it is tested on
// every platform; globalProc (win32_windows.go) calls it.
func uiaHook(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	return uiaHookFor(hwnd, msg, wp, lp, false)
}

// uiaHookFor is uiaHook for a top-level or (popup) a popup window,
// which the hook is told about with winhook.Popup.
func uiaHookFor(hwnd uintptr, msg uint32, wp, lp uintptr, popup bool) (uintptr, bool) {
	flag := uint32(0)
	if popup {
		flag = winhook.Popup
	}
	switch msg {
	case 0x8000 + 60: // trace only (#544): run on the window's thread
		winhook.Call(hwnd, msg|flag, wp, lp)
		return 0, true
	case winhook.WM_GETOBJECT:
		return winhook.Call(hwnd, msg|flag, wp, lp)
	case winhook.WM_DESTROY:
		winhook.Call(hwnd, msg|flag, wp, lp) // the window still handles it
	}
	return 0, false
}
