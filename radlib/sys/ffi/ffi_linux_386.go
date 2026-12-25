//go:build linux && 386

// The linux/386 Frame: the i386 System V ABI (cdecl), as glibc uses it
// (see ffi_linux.go). Every argument goes on the stack in 4-byte slots,
// in order: an int or pointer takes one slot, a 64-bit integer or a
// double two (low half first), a float one. Integer results come back in
// EAX (R0) and EDX (R1); float and double results in the x87 register
// st0, which the trampoline stores in F[0] as a double. Every struct
// result, small ones included, is returned through a hidden pointer
// passed as the first argument (add it with Ptr); the callee pops it,
// which the trampoline allows for.
//
// C runs with the x87 precision the Go runtime sets (53-bit, as under
// real cgo), and a long double result is rounded to a double in F[0].

package ffi

import (
	"errors"
	"math"
	"unsafe"
)

const maxStack = 32 // 4-byte slots: 128 bytes of arguments

// Frame holds the arguments and results of one C call. Its layout up to
// errno is shared with the assembly trampoline (trampoline_linux_386.s).
type Frame struct {
	fn      uintptr           // 0
	nstack  uintptr           // 4
	stack   [maxStack]uintptr // 8
	R0, R1  uintptr           // 136, 140: EAX, EDX
	F       [4]float64        // 144: st0 in F[0] (0 if none); F[1:] untouched
	errnoFn uintptr           // 176: __errno_location
	errno   int32             // 180: errno after the call

	err error

	// keep holds the pointers given to Ptr, so that what they point to
	// stays alive until Call returns.
	keep  [maxStack]unsafe.Pointer
	nkeep int
}

// Reset clears the frame for reuse.
func (f *Frame) Reset() { *f = Frame{} }

// Int adds an integer argument: one 4-byte stack slot on 386.
func (f *Frame) Int(v uintptr) *Frame { return f.Stack(v) }

// Int64 adds a 64-bit integer argument: one integer argument on amd64,
// two 4-byte stack slots (low half first) on 386.
//
// Experimental: part of the Linux backend, which is not finished.
func (f *Frame) Int64(v int64) *Frame {
	return f.Stack(uintptr(uint64(v))).Stack(uintptr(uint64(v) >> 32))
}

// Float adds a double argument: two 4-byte stack slots on 386.
func (f *Frame) Float(v float64) *Frame {
	b := math.Float64bits(v)
	return f.Stack(uintptr(b)).Stack(uintptr(b >> 32))
}

// Float32 adds a C float argument: one 4-byte stack slot on 386. (A
// variadic C function takes floats promoted to double: use Float.)
func (f *Frame) Float32(v float32) *Frame {
	return f.Stack(uintptr(math.Float32bits(v)))
}

// Int32 adds a C int (int32_t) argument: one 4-byte stack slot on 386.
func (f *Frame) Int32(v int32) *Frame { return f.Stack(uintptr(v)) }

// Uint32 adds a C unsigned int (uint32_t) argument: one 4-byte stack
// slot on 386.
func (f *Frame) Uint32(v uint32) *Frame { return f.Stack(uintptr(v)) }

// Stack adds a raw 4-byte stack slot.
func (f *Frame) Stack(v uintptr) *Frame {
	if f.nstack >= maxStack {
		f.err = errors.New("ffi: too many stack arguments")
		return f
	}
	f.stack[f.nstack] = v
	f.nstack++
	return f
}

// Int64Result is a 64-bit integer result: R0 on amd64, R1:R0 (EDX:EAX)
// on 386.
//
// Experimental: part of the Linux backend, which is not finished.
func (f *Frame) Int64Result() int64 { return int64(uint64(f.R1)<<32 | uint64(f.R0)) }

// Float32Result is a C float result: the low half of F[0] (XMM0) on
// amd64; on 386 F[0] holds it widened to a double.
func (f *Frame) Float32Result() float32 { return float32(f.F[0]) }

// intRegs is the number of integer argument registers: none, every
// argument is on the stack.
const intRegs = 0
