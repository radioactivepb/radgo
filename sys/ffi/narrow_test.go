//go:build darwin || (linux && (amd64 || arm64))

package ffi

import (
	"math"
	"testing"
)

// Register arguments: a float32 sits in the low 32 bits of its register
// with the high bits zero; int32 is sign-extended and uint32 zero-extended.
func TestNarrowRegisters(t *testing.T) {
	var f Frame
	f.Float32(1.5).Float(2.5).Int32(-2).Uint32(0xfffffffe)
	if got := math.Float64bits(f.floats[0]); got != uint64(math.Float32bits(1.5)) {
		t.Errorf("float32 register = %#x", got)
	}
	if f.floats[1] != 2.5 {
		t.Errorf("float64 register = %v", f.floats[1])
	}
	if f.ints[0] != ^uintptr(1) {
		t.Errorf("int32 register = %#x, want sign-extended", f.ints[0])
	}
	if f.ints[1] != 0xfffffffe {
		t.Errorf("uint32 register = %#x, want zero-extended", f.ints[1])
	}
}

// Stack arguments past the registers: one 8-byte slot each, with 32-bit
// values extended as in registers (System V amd64, darwin/amd64).
func TestNarrowStackSlots(t *testing.T) {
	if packStack4 {
		t.Skip("darwin/arm64 packs 4-byte stack arguments")
	}
	var f Frame
	for i := 0; i < maxFloat; i++ {
		f.Float32(float32(i))
	}
	for i := 0; i < intRegs; i++ {
		f.Int32(int32(i))
	}
	f.Float32(-1).Int32(-3).Uint32(7).Float32(2)
	want := []uintptr{
		uintptr(math.Float32bits(-1)),
		^uintptr(2),
		7,
		uintptr(math.Float32bits(2)),
	}
	if int(f.nstack) != len(want) {
		t.Fatalf("nstack = %d, want %d", f.nstack, len(want))
	}
	for i, w := range want {
		if f.stack[i] != w {
			t.Errorf("stack[%d] = %#x, want %#x", i, f.stack[i], w)
		}
	}
}

// pack4 is the darwin/arm64 rule: consecutive 4-byte stack arguments share
// an 8-byte slot, and an 8-byte argument starts a new, aligned one.
func TestPack4(t *testing.T) {
	var f Frame
	f.pack4(1)
	f.pack4(2)
	f.pack4(3)
	f.Stack(4)
	f.pack4(5)
	f.Float(6) // registers are free, so this does not touch the stack
	f.pack4(6)
	want := []uintptr{2<<32 | 1, 3, 4, 6<<32 | 5}
	if int(f.nstack) != len(want) {
		t.Fatalf("nstack = %d, want %d", f.nstack, len(want))
	}
	for i, w := range want {
		if f.stack[i] != w {
			t.Errorf("stack[%d] = %#x, want %#x", i, f.stack[i], w)
		}
	}

	// A full stack sets the error and does not mark a half slot.
	f.Reset()
	for i := 0; i < maxStack; i++ {
		f.Stack(0)
	}
	f.pack4(1)
	if f.err == nil || f.half {
		t.Fatalf("pack4 on a full stack: err %v, half %v", f.err, f.half)
	}
}

func TestNarrowResults(t *testing.T) {
	var f Frame
	// Undefined upper bits, as a callee may leave them.
	f.F[0] = math.Float64frombits(0xdeadbeef_00000000 | uint64(math.Float32bits(-0.25)))
	f.R0 = 0xdeadbeef_fffffff9
	if got := f.Float32Result(); got != -0.25 {
		t.Errorf("Float32Result = %v", got)
	}
	if got := f.Int32Result(); got != -7 {
		t.Errorf("Int32Result = %d", got)
	}
	if got := f.Uint32Result(); got != 0xfffffff9 {
		t.Errorf("Uint32Result = %#x", got)
	}
}
