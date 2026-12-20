package ffi

import (
	"testing"
	"unsafe"
)

func TestFrameLayout(t *testing.T) {
	var f Frame
	for _, c := range []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"fn", unsafe.Offsetof(f.fn), 0},
		{"ints", unsafe.Offsetof(f.ints), 8},
		{"floats", unsafe.Offsetof(f.floats), 72},
		{"nstack", unsafe.Offsetof(f.nstack), 136},
		{"stack", unsafe.Offsetof(f.stack), 144},
		{"R0", unsafe.Offsetof(f.R0), 272},
		{"R1", unsafe.Offsetof(f.R1), 280},
		{"F", unsafe.Offsetof(f.F), 288},
	} {
		if c.got != c.want {
			t.Errorf("offset of %s = %d, want %d", c.name, c.got, c.want)
		}
	}
}
