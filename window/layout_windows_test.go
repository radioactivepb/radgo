//go:build windows

package window

import (
	"testing"
	"unsafe"
)

// Structs this package passes to Win32 itself (radlib's sys/win32 pins
// its own in its TestStructSizes). Sizes from the Windows SDK headers,
// x86 and x64; run with GOARCH=386 as well (#85).
func TestWin32LayoutSizes(t *testing.T) {
	is64 := unsafe.Sizeof(uintptr(0)) == 8
	pick := func(s32, s64 uintptr) uintptr {
		if is64 {
			return s64
		}
		return s32
	}
	if got, want := unsafe.Sizeof(highContrast{}), pick(12, 16); got != want {
		t.Errorf("HIGHCONTRASTW: %d bytes, want %d", got, want)
	}
}
