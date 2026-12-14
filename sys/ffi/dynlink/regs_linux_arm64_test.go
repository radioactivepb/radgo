//go:build linux && arm64

package dynlink_test

import (
	"encoding/binary"
	"math"
	"syscall"
	"testing"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
)

// recorder64 is what the AArch64 recorder stores: d0-d7, x0-x8 and the
// first recStack64 stack slots, as the callee saw them.
type recorder64 struct {
	d     [8]uint64
	x     [9]uint64
	stack [recStack64]uint64
}

const recStack64 = 8

// Values the recorder returns: x0 and s0 carry garbage in their upper
// halves (AAPCS64 leaves them undefined for int and float results), x1
// and d1-d3 are the second integer word and the rest of a homogeneous
// float aggregate, and indirectMagic is written through x8.
const (
	retX1         = 0x0123456789abcdef
	indirectMagic = 0x5eed_f00d_cafe_b0b0
)

var retHFA = [3]float64{2.5, -3.25, 4e10}

// newRecorder64 returns a C function, in hand-assembled AArch64 machine
// code, that records its argument registers and stack slots into rec,
// stores indirectMagic at the address in x8 if x8 is not 0, and returns
// retInt in w0 and retFloat in s0 (with garbage above both), retX1 in x1
// and retHFA in d1-d3.
func newRecorder64(t *testing.T, retInt uint32, retFloat float32) (fn uintptr, rec *recorder64) {
	t.Helper()
	data, err := syscall.Mmap(-1, 0, 4096, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Skip("mmap:", err)
	}
	t.Cleanup(func() { syscall.Munmap(data) })
	rec = (*recorder64)(unsafe.Pointer(&data[0]))

	var c []byte
	op := func(v uint32) { c = binary.LittleEndian.AppendUint32(c, v) }
	mov64 := func(d uint32, v uint64) { // movz, then movk for each higher half-word
		op(0xd2800000 | uint32(v&0xffff)<<5 | d)
		for hw := uint32(1); hw < 4; hw++ {
			op(0xf2800000 | hw<<21 | uint32(v>>(16*hw)&0xffff)<<5 | d)
		}
	}
	const x9, x10, sp = 9, 10, 31
	mov64(x9, uint64(uintptr(unsafe.Pointer(rec))))
	for n := uint32(0); n < 8; n++ { // str dN, [x9, #8n]
		op(0xfd000000 | n<<10 | x9<<5 | n)
	}
	for n := uint32(0); n < 9; n++ { // str xN, [x9, #64+8n]
		op(0xf9000000 | (8+n)<<10 | x9<<5 | n)
	}
	for i := uint32(0); i < recStack64; i++ {
		op(0xf9400000 | i<<10 | sp<<5 | x10)      // ldr x10, [sp, #8i]
		op(0xf9000000 | (17+i)<<10 | x9<<5 | x10) // str x10, [x9, #136+8i]
	}
	op(0xb4000000 | 6<<5 | 8) // cbz x8, skipping the five instructions below
	mov64(x10, indirectMagic)
	op(0xf9000000 | 8<<5 | x10) // str x10, [x8]

	mov64(x10, 0xdeadbeef_00000000|uint64(math.Float32bits(retFloat)))
	op(0x9e670000 | x10<<5 | 0) // fmov d0, x10
	for i, v := range retHFA {
		mov64(x10, math.Float64bits(v))
		op(0x9e670000 | x10<<5 | uint32(i+1)) // fmov dN, x10
	}
	mov64(1, retX1)
	mov64(0, 0xfeedface_00000000|uint64(retInt))
	op(0xd65f03c0) // ret

	code, err := syscall.Mmap(-1, 0, 4096, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Skip("mmap:", err)
	}
	t.Cleanup(func() { syscall.Munmap(code) })
	copy(code, c)
	// Making the page executable after writing it lets the kernel
	// synchronize the instruction cache with what was written.
	if err := syscall.Mprotect(code, syscall.PROT_READ|syscall.PROT_EXEC); err != nil {
		t.Skip("no executable memory:", err)
	}
	return uintptr(unsafe.Pointer(&code[0])), rec
}

// AAPCS64 argument passing: floats in d0-d7 (a float32 in the low half),
// integers in x0-x7 (int32 sign-extended, uint32 zero-extended), the
// rest in 8-byte stack slots in order whatever their kind, and the
// indirect result address in x8 without shifting the other arguments.
// Results: w0 and s0 with garbage above them, x1, and an HFA in d0-d3.
func TestAAPCS64Registers(t *testing.T) {
	fn, rec := newRecorder64(t, uint32(0xfffffff6), -1.5) // returns -10, -1.5
	var big [4]uint64
	var f ffi.Frame
	for i := 0; i < 8; i++ {
		if i%2 == 0 {
			f.Float32(float32(i) + 0.5)
		} else {
			f.Float(float64(i) + 0.25)
		}
	}
	f.Int32(-1).Uint32(0xffffffff).Int(3).Int32(4).Int32(-5).Uint32(6).Int64(-7).Bool(true)
	f.IndirectResult(unsafe.Pointer(&big))
	// Stack, in order.
	f.Float32(10.5).Int32(-11).Float(12.25).Uint32(13).Float32(-14).Int(15)
	if err := f.Call(fn); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 8; i++ {
		var want uint64
		if i%2 == 0 {
			want = uint64(math.Float32bits(float32(i) + 0.5))
		} else {
			want = math.Float64bits(float64(i) + 0.25)
		}
		if rec.d[i] != want {
			t.Errorf("d%d = %#x, want %#x", i, rec.d[i], want)
		}
	}
	wantX := [9]uint64{^uint64(0), 0xffffffff, 3, 4, ^uint64(4), 6, ^uint64(6), 1, uint64(uintptr(unsafe.Pointer(&big)))}
	if rec.x != wantX {
		t.Errorf("x0-x8 = %#x, want %#x", rec.x, wantX)
	}
	wantStack := []uint64{
		uint64(math.Float32bits(10.5)),
		^uint64(10),
		math.Float64bits(12.25),
		13,
		uint64(math.Float32bits(-14)),
		15,
	}
	for i, w := range wantStack {
		if rec.stack[i] != w {
			t.Errorf("stack slot %d = %#x, want %#x", i, rec.stack[i], w)
		}
	}
	if big[0] != indirectMagic {
		t.Errorf("indirect result = %#x, want %#x written through x8", big[0], uint64(indirectMagic))
	}

	if got := f.Float32Result(); got != -1.5 {
		t.Errorf("Float32Result = %v, want -1.5", got)
	}
	if got := f.Int32Result(); got != -10 {
		t.Errorf("Int32Result = %d, want -10", got)
	}
	if got := f.Uint32Result(); got != 0xfffffff6 {
		t.Errorf("Uint32Result = %#x", got)
	}
	if f.R1 != retX1 {
		t.Errorf("R1 = %#x, want %#x", f.R1, uint64(retX1))
	}
	if got := [3]float64{f.F[1], f.F[2], f.F[3]}; got != retHFA {
		t.Errorf("F[1:4] = %v, want %v", got, retHFA)
	}

	// Without IndirectResult x8 is 0, and the next call starts clean.
	f.Reset()
	if err := f.Call(fn); err != nil {
		t.Fatal(err)
	}
	if rec.x[8] != 0 {
		t.Errorf("x8 after Reset = %#x, want 0", rec.x[8])
	}
}
