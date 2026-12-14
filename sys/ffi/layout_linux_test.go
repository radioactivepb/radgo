//go:build linux && (amd64 || arm64 || 386)

package ffi

import (
	"runtime"
	"testing"
	"unsafe"
)

// The trampolines address Frame fields by fixed offsets.
func TestFrameLayout(t *testing.T) {
	var f Frame
	got := map[string]uintptr{
		"fn":      unsafe.Offsetof(f.fn),
		"nstack":  unsafe.Offsetof(f.nstack),
		"stack":   unsafe.Offsetof(f.stack),
		"R0":      unsafe.Offsetof(f.R0),
		"R1":      unsafe.Offsetof(f.R1),
		"F":       unsafe.Offsetof(f.F),
		"errnoFn": unsafe.Offsetof(f.errnoFn),
		"errno":   unsafe.Offsetof(f.errno),
	}
	want := map[string]uintptr{ // trampoline_linux_amd64.s and _arm64.s (see also layout_linux_arm64_test.go)
		"fn": 0, "nstack": 136, "stack": 144, "R0": 272, "R1": 280,
		"F": 288, "errnoFn": 320, "errno": 328,
	}
	if runtime.GOARCH == "386" { // trampoline_linux_386.s
		want = map[string]uintptr{
			"fn": 0, "nstack": 4, "stack": 8, "R0": 136, "R1": 140,
			"F": 144, "errnoFn": 176, "errno": 180,
		}
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("offset of %s = %d, want %d", k, got[k], w)
		}
	}
}

// Too many arguments is an error from Call, not a crash.
func TestTooManyArgs(t *testing.T) {
	var f Frame
	for i := 0; i < 64; i++ {
		f.Int(uintptr(i))
	}
	if err := f.Call(1); err == nil || err.Error() != "ffi: too many stack arguments" {
		t.Fatalf("Call = %v", err)
	}
}
