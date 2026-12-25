//go:build linux && arm64

package ffi

import "unsafe"

// intRegs is the number of integer argument registers: x0-x7 in AAPCS64.
const intRegs = 8

// IndirectResult sets the address C writes a struct result to when the
// struct is returned in memory: in AAPCS64, a struct larger than 16
// bytes that is not a homogeneous float aggregate of up to four members
// (those come back in F, smaller structs in R0 and R1). The address goes
// in x8, not in an argument register, so it does not shift the other
// arguments; p must point to memory of at least the struct's size. As
// with Ptr, what p points to is moved to the heap and kept alive until
// Call returns.
//
// Only linux/arm64 has it. On amd64 the address is instead the first
// integer argument (add it first with Ptr), and on 386 too (the callee
// pops it).
//
// Experimental: part of the Linux backend, which is not finished.
func (f *Frame) IndirectResult(p unsafe.Pointer) *Frame {
	escapes(p)
	if f.nkeep < len(f.keep) {
		f.keep[f.nkeep] = p
		f.nkeep++
	}
	f.x8 = uintptr(p)
	return f
}
