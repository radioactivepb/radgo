//go:build linux && arm64

package ffi

import (
	"testing"
	"unsafe"
)

// The fields only the arm64 trampoline reads by offset beyond the shared
// ones TestFrameLayout checks.
func TestFrameLayoutARM64(t *testing.T) {
	var f Frame
	for _, c := range []struct {
		name      string
		got, want uintptr
	}{
		{"ints", unsafe.Offsetof(f.ints), 8},
		{"floats", unsafe.Offsetof(f.floats), 72},
		{"x8", unsafe.Offsetof(f.x8), 336},
	} {
		if c.got != c.want {
			t.Errorf("offset of %s = %d, want %d", c.name, c.got, c.want)
		}
	}
}
