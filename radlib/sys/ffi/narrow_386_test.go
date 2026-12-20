//go:build linux && 386

package ffi

import (
	"math"
	"testing"
)

// On 386 every 32-bit argument takes one 4-byte stack slot, in order.
func TestNarrow386Slots(t *testing.T) {
	var f Frame
	f.Int32(-2).Uint32(0xfffffffe).Float32(1.5)
	want := []uintptr{0xfffffffe, 0xfffffffe, uintptr(math.Float32bits(1.5))}
	if int(f.nstack) != len(want) {
		t.Fatalf("nstack = %d, want %d", f.nstack, len(want))
	}
	for i, w := range want {
		if f.stack[i] != w {
			t.Errorf("stack[%d] = %#x, want %#x", i, f.stack[i], w)
		}
	}
	f.R0 = 0xfffffff9
	if got := f.Int32Result(); got != -7 {
		t.Errorf("Int32Result = %d", got)
	}
	if got := f.Uint32Result(); got != 0xfffffff9 {
		t.Errorf("Uint32Result = %#x", got)
	}
}
