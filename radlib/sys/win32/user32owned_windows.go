//go:build windows

package win32

// Owned windows: enabling and disabling a window, and its owner.

var (
	procEnableWindow    = user32.Proc("EnableWindow")
	procIsWindowEnabled = user32.Proc("IsWindowEnabled")
	procGetWindow       = user32.Proc("GetWindow")
)

// EnableWindow enables or disables mouse and keyboard input to a
// window, as a modal dialog does to its owner. It reports whether the
// window was disabled before the call.
func EnableWindow(h HWND, enable bool) (wasDisabled bool) {
	var e uintptr
	if enable {
		e = 1
	}
	r, _, _ := procEnableWindow.Call(uintptr(h), e)
	return r != 0
}

// IsWindowEnabled reports whether the window takes mouse and keyboard
// input.
func IsWindowEnabled(h HWND) bool { r, _, _ := procIsWindowEnabled.Call(uintptr(h)); return r != 0 }

// GetWindow returns the window in relation rel to h (GW_OWNER: its
// owner), or 0.
func GetWindow(h HWND, rel uint32) HWND {
	r, _, _ := procGetWindow.Call(uintptr(h), uintptr(rel))
	return HWND(r)
}
