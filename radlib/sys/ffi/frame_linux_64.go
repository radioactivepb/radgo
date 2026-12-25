//go:build linux && (amd64 || arm64)

// The 64-bit Linux Frame: the System V AMD64 ABI on amd64 and the
// generic AAPCS64 on arm64 (see ffi_linux.go). The two differ only in
// the number of integer argument registers (intRegs) and in arm64's
// indirect result register x8 (ffi_linux_arm64.go).

package ffi

import (
	"errors"
	"math"
	"unsafe"
)

const (
	maxInt   = 8 // the darwin layout; six are used on amd64
	maxFloat = 8
	maxStack = 16
)

// Frame holds the arguments and results of one C call. Its layout up to
// F is the darwin one and is shared with the assembly trampolines
// (trampoline_linux_amd64.s, trampoline_linux_arm64.s).
type Frame struct {
	fn      uintptr           // 0
	ints    [maxInt]uintptr   // 8
	floats  [maxFloat]float64 // 72
	nstack  uintptr           // 136
	stack   [maxStack]uintptr // 144
	R0, R1  uintptr           // 272, 280: RAX, RDX; x0, x1
	F       [4]float64        // 288: XMM0, XMM1; d0-d3
	errnoFn uintptr           // 320: __errno_location
	errno   int32             // 328: errno after the call
	x8      uintptr           // 336: arm64 indirect result address

	ni, nf int
	err    error

	// half is set when the last stack slot holds one 4-byte argument
	// and its upper half is free for the next. Only darwin/arm64 packs
	// stack arguments; it is here so that pack4 can be tested on Linux.
	half bool

	// keep holds the pointers given to Ptr, so that what they point to
	// stays alive until Call returns.
	keep  [maxInt + maxStack + 1]unsafe.Pointer
	nkeep int
}

// Reset clears the frame for reuse.
func (f *Frame) Reset() { *f = Frame{} }

// Int adds an integer argument. Arguments past the sixth (amd64) or
// eighth (arm64) go to the stack.
func (f *Frame) Int(v uintptr) *Frame {
	if f.ni < intRegs {
		f.ints[f.ni] = v
		f.ni++
		return f
	}
	return f.Stack(v)
}

// Float adds a C double argument (for a C float, use Float32).
// Arguments past the eighth go to the stack.
func (f *Frame) Float(v float64) *Frame {
	if f.nf < maxFloat {
		f.floats[f.nf] = v
		f.nf++
		return f
	}
	return f.Stack(*(*uintptr)(unsafe.Pointer(&v)))
}

// Stack adds a raw 8-byte stack slot.
func (f *Frame) Stack(v uintptr) *Frame {
	if f.nstack >= maxStack {
		f.err = errors.New("ffi: too many stack arguments")
		return f
	}
	f.stack[f.nstack] = v
	f.nstack++
	f.half = false
	return f
}

// Int64 adds a 64-bit integer argument: one integer argument on amd64
// and arm64, two 4-byte stack slots (low half first) on 386.
//
// Experimental: part of the Linux backend, which is not finished.
func (f *Frame) Int64(v int64) *Frame { return f.Int(uintptr(v)) }

// Float32 adds a C float argument. On amd64 and arm64 it goes in the low
// half of a vector register, or of a stack slot past the eighth float.
func (f *Frame) Float32(v float32) *Frame {
	return f.Float(math.Float64frombits(uint64(math.Float32bits(v))))
}

// Int64Result is a 64-bit integer result: R0 on amd64 and arm64, R1:R0
// (EDX:EAX) on 386.
//
// Experimental: part of the Linux backend, which is not finished.
func (f *Frame) Int64Result() int64 { return int64(f.R0) }

// Float32Result is a C float result: the low half of F[0] (XMM0 on
// amd64, s0 on arm64); on 386 F[0] holds it widened to a double.
func (f *Frame) Float32Result() float32 {
	return math.Float32frombits(uint32(math.Float64bits(f.F[0])))
}
