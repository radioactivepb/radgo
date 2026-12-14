//go:build linux && amd64

package dynlink_test

import (
	"encoding/binary"
	"math"
	"syscall"
	"testing"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
)

// recorder is a C function, in hand-assembled x86-64 machine code, that
// stores xmm0-xmm7, the six integer argument registers and the first
// nstack stack slots into rec, then returns eax and xmm0 with garbage in
// their upper halves.
type recorder struct {
	xmm   [8]uint64
	ints  [6]uint64
	stack [8]uint64
}

const recStack = 8

func newRecorder(t *testing.T, retInt uint32, retFloat float32) (fn uintptr, rec *recorder) {
	t.Helper()
	mem, err := syscall.Mmap(-1, 0, 4096, syscall.PROT_READ|syscall.PROT_WRITE|syscall.PROT_EXEC, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Skip("no executable memory:", err)
	}
	t.Cleanup(func() { syscall.Munmap(mem) })
	// The record lives in the same mapping, after the code.
	rec = (*recorder)(unsafe.Pointer(&mem[2048]))

	var c []byte
	le32 := func(v uint32) { c = binary.LittleEndian.AppendUint32(c, v) }
	le64 := func(v uint64) { c = binary.LittleEndian.AppendUint64(c, v) }

	c = append(c, 0x48, 0xb8) // movabs rax, rec
	le64(uint64(uintptr(unsafe.Pointer(rec))))
	for n := 0; n < 8; n++ { // movsd [rax+8n], xmmN
		c = append(c, 0xf2, 0x0f, 0x11, byte(0x80|n<<3))
		le32(uint32(8 * n))
	}
	// mov [rax+64+8i], reg for rdi, rsi, rdx, rcx, r8, r9.
	for i, r := range []struct{ rex, reg byte }{{0x48, 7}, {0x48, 6}, {0x48, 2}, {0x48, 1}, {0x4c, 0}, {0x4c, 1}} {
		c = append(c, r.rex, 0x89, 0x80|r.reg<<3)
		le32(uint32(64 + 8*i))
	}
	for i := 0; i < recStack; i++ {
		c = append(c, 0x48, 0x8b, 0x8c, 0x24) // mov rcx, [rsp+8+8i]
		le32(uint32(8 + 8*i))
		c = append(c, 0x48, 0x89, 0x88) // mov [rax+112+8i], rcx
		le32(uint32(112 + 8*i))
	}
	c = append(c, 0x48, 0xb9) // movabs rcx, garbage<<32 | float bits
	le64(0xdeadbeef_00000000 | uint64(math.Float32bits(retFloat)))
	c = append(c, 0x66, 0x48, 0x0f, 0x6e, 0xc1) // movq xmm0, rcx
	c = append(c, 0x48, 0xb8)                   // movabs rax, garbage<<32 | int
	le64(0xfeedface_00000000 | uint64(retInt))
	c = append(c, 0xc3) // ret
	if len(c) > 2048 {
		t.Fatal("recorder code too long")
	}
	copy(mem, c)
	return uintptr(unsafe.Pointer(&mem[0])), rec
}

// More float32, float64 and 32-bit integer arguments than there are
// registers: the rest go to 8-byte stack slots in order, float32 in the
// low half, int32 sign-extended (System V amd64).
func TestFloat32StackSpill(t *testing.T) {
	fn, rec := newRecorder(t, uint32(0xfffffff6), -1.5) // returns -10, -1.5
	var f ffi.Frame
	// Registers: xmm0-7 and the six integer registers.
	for i := 0; i < 8; i++ {
		if i%2 == 0 {
			f.Float32(float32(i) + 0.5)
		} else {
			f.Float(float64(i) + 0.25)
		}
	}
	f.Int32(-1).Uint32(0xffffffff).Int(3).Int32(4).Int32(-5).Uint32(6)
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
		if rec.xmm[i] != want {
			t.Errorf("xmm%d = %#x, want %#x", i, rec.xmm[i], want)
		}
	}
	wantInts := [6]uint64{^uint64(0), 0xffffffff, 3, 4, ^uint64(4), 6}
	if rec.ints != wantInts {
		t.Errorf("integer registers = %#x, want %#x", rec.ints, wantInts)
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

	// The results carry garbage in their upper halves.
	if got := f.Float32Result(); got != -1.5 {
		t.Errorf("Float32Result = %v, want -1.5", got)
	}
	if got := f.Int32Result(); got != -10 {
		t.Errorf("Int32Result = %d, want -10", got)
	}
	if got := f.Uint32Result(); got != 0xfffffff6 {
		t.Errorf("Uint32Result = %#x", got)
	}
}
