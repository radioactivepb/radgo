//go:build windows

package window

import (
	"syscall"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// FillRect is not in radlib's sys/win32 yet; it is declared here until
// radlib adds it. user32.dll is a KnownDLL, so the lazy load by name
// can't pick up a planted copy.
var procFillRect = syscall.NewLazyDLL("user32.dll").NewProc("FillRect")

func fillRect(dc win32.HDC, r *win32.Rect, brush win32.HBRUSH) {
	if procFillRect.Find() != nil {
		return
	}
	procFillRect.Call(uintptr(dc), uintptr(unsafe.Pointer(r)), uintptr(brush))
}
