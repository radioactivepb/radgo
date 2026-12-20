// Package winhook connects package window's window procedure on Windows
// to the accessibility adapter in package a11y, without an exported API
// on either side.
//
// Package window calls Call from its window procedure, on the window's
// UI thread, for WM_GETOBJECT and WM_DESTROY of its top-level and popup
// windows (not for its message-only window). The a11y adapter serves a
// popup window as a fragment root of its own when package widget named
// it through internal/a11ypopup (radgo #36), and leaves it alone
// otherwise. Package a11y installs
// the hook with Set. Design: a11y/UIA_DESIGN.md, section 3.
//
// The package has no Win32 code and builds on every platform, so its
// tests run anywhere.
package winhook

import "sync/atomic"

// The messages package window passes to the hook.
const (
	WM_DESTROY   = 0x0002
	WM_GETOBJECT = 0x003D
)

// Popup is set in the message package window passes for a popup
// window, so the hook serves a popup only when it was told about it
// (internal/a11ypopup) and leaves it to DefWindowProc otherwise.
const Popup uint32 = 1 << 31

// Hook is called by package window, on the window's UI thread, for
// WM_GETOBJECT and WM_DESTROY of a top-level or popup window. handled false
// means the window procedure carries on as if there were no hook. For
// WM_DESTROY the window procedure ignores both results and always goes
// on with its own handling.
//
// A hook runs inside the window procedure: it must not block on the
// app's goroutine, must not call app code, and must not panic.
type Hook func(hwnd uintptr, msg uint32, wp, lp uintptr) (result uintptr, handled bool)

// entry boxes a Hook so it can be stored atomically and compared by
// identity: each Set makes a new entry.
type entry struct{ h Hook }

var current atomic.Pointer[entry]

// Set installs h as the process's hook, replacing any hook installed
// before, and returns a function that removes it. remove does nothing if
// another Set has replaced h since, and is safe to call more than once.
// Set(nil) removes the current hook. Set and remove may be called from
// any goroutine, also while Call runs on another thread.
func Set(h Hook) (remove func()) {
	if h == nil {
		current.Store(nil)
		return func() {}
	}
	e := &entry{h}
	current.Store(e)
	return func() { current.CompareAndSwap(e, nil) }
}

// Call passes a message to the installed hook, if there is one. With no
// hook it returns 0, false.
func Call(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
	e := current.Load()
	if e == nil {
		return 0, false
	}
	return e.h(hwnd, msg, wp, lp)
}
