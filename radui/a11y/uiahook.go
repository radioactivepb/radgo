package a11y

// The window procedure hook of the Windows adapter (UIA_DESIGN.md
// section 3.3). No build tag: package window calls it through
// internal/winhook on Windows only, and the tests drive it on every
// platform with the fake UIA.

import (
	"runtime/debug"

	"git.radon.win/radon/radgo/radui/internal/winhook"
)

// hookFuncs is what the hook needs from its owner (the adapter in slice
// 4, the gate A0 test before that). Each runs on the window's UI thread
// and must not call app code or wait for the app's goroutine.
type hookFuncs struct {
	// root returns the root provider of hwnd with a temporary reference
	// taken for the hook (under the owner's lock: addRef is allowed
	// there), or nil when the window has none. The hook drops the
	// reference after UiaReturnRawElementProvider returns.
	root func(hwnd uintptr) *comObject
	// popupRoot is root for a popup window (winhook.Popup): it returns
	// only a root the owner already has for it, never a pending one,
	// so a popup nobody named stays with DefWindowProc. Nil: popups are
	// left alone.
	popupRoot func(hwnd uintptr) *comObject
	// asked, if set, is told that a client asked for hwnd's root
	// (lParam UiaRootObjectId): the adapter becomes active.
	asked func(hwnd uintptr)
	// destroyed, if set, runs first on WM_DESTROY: the owner removes the
	// window's root from its map, marks it dead and hands its references
	// to the adapter thread.
	destroyed func(hwnd uintptr)
}

// uiaHook returns the hook for winhook.Set. Once set it stays installed
// for the life of the process, also after the adapter closes (the lead's
// decision for slice 3, #51): WM_DESTROY then still reaches UIA as
// UiaReturnRawElementProvider(hwnd, 0, 0, NULL), which drops whatever UIA
// still keeps for the window, including a dead root it holds after
// Close. That call is made whenever the UIA DLL is loaded (outside is
// set), whether or not the window ever had a root.
//
// WM_GETOBJECT is forwarded unfiltered when the window has a root
// (section 3.3), with no lock held, because UIA calls the root back on
// this thread before UiaReturnRawElementProvider returns. Without a
// root, the message is left to DefWindowProc.
//
// A panic in the hook or in what it calls (the owner's funcs, the call
// out to UIA) must not unwind through DispatchMessage (internal/winhook):
// it is recovered, reported through callbackPanic, and the message is
// left to DefWindowProc (0, false). The root's temporary reference is
// still dropped, and on WM_DESTROY UIA's cleanup still runs after the
// owner's destroyed panics.
func uiaHook(f hookFuncs) winhook.Hook {
	return func(hwnd uintptr, msg uint32, wp, lp uintptr) (res uintptr, handled bool) {
		defer func() {
			if v := recover(); v != nil {
				res, handled = 0, false
				callbackPanic(v, debug.Stack())
			}
		}()
		get := f.root
		if msg&winhook.Popup != 0 {
			msg &^= winhook.Popup
			get = f.popupRoot
		}
		switch msg {
		case 0x8000 + 60:
			zzRun()
			return 0, true
		case winhook.WM_GETOBJECT:
			if outside == nil || get == nil {
				return 0, false
			}
			if (zzV == "only25" && int32(lp) != uiaRootObjectID) ||
				(zzV == "only25and4" && int32(lp) != uiaRootObjectID && int32(lp) != -4) {
				return 0, false
			}
			r := get(hwnd)
			zzLog("WM_GETOBJECT %d, answered %v", int32(lp), r != nil)
			if r == nil {
				return 0, false
			}
			defer r.release()
			if int32(lp) == uiaRootObjectID && f.asked != nil {
				f.asked(hwnd)
			}
			return provideRoot(hwnd, wp, lp, r), true
		case winhook.WM_DESTROY:
			if outside != nil {
				defer provideRoot(hwnd, 0, 0, nil)
			}
			if f.destroyed != nil {
				f.destroyed(hwnd)
			}
		}
		return 0, false
	}
}
