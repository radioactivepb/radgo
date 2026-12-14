//go:build darwin || (linux && (amd64 || arm64))

package ffi

import "runtime"

// packStack4 reports whether 4-byte arguments on the stack are packed
// into 4-byte slots, as Apple's arm64 ABI does (each stack argument is
// aligned to its own size). The System V amd64 ABI gives every stack
// argument an 8-byte slot.
const packStack4 = runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"

// Int32 adds a C int (int32_t) argument, sign-extended to the register
// width. Arguments past the last integer register go to the stack: one
// 8-byte slot each on amd64, while on darwin/arm64 two Int32, Uint32 or
// Float32 stack arguments in a row share one slot, as the ABI packs them
// (a Stack, Int, Ptr, Bool or Float argument after them starts a new
// slot).
func (f *Frame) Int32(v int32) *Frame {
	if f.ni < intRegs {
		return f.Int(uintptr(int64(v)))
	}
	return f.stack4(uint32(v), uintptr(int64(v)))
}

// Uint32 adds a C unsigned int (uint32_t) argument, zero-extended to the
// register width. Stack arguments are placed as for Int32.
func (f *Frame) Uint32(v uint32) *Frame {
	if f.ni < intRegs {
		return f.Int(uintptr(v))
	}
	return f.stack4(v, uintptr(v))
}

// stack4 adds a 4-byte stack argument: in its own 8-byte slot (wide, the
// value extended to 64 bits), or on darwin/arm64 in the upper half of the
// previous slot if a 4-byte argument left it free.
func (f *Frame) stack4(bits uint32, wide uintptr) *Frame {
	if !packStack4 {
		return f.Stack(wide)
	}
	return f.pack4(bits)
}

// pack4 adds a 4-byte stack argument the darwin/arm64 way. It is apart
// from stack4 so that tests can run it on any system.
func (f *Frame) pack4(bits uint32) *Frame {
	if f.half {
		f.stack[f.nstack-1] |= uintptr(bits) << 32
		f.half = false
		return f
	}
	n := f.nstack
	f.Stack(uintptr(bits))
	f.half = f.nstack > n
	return f
}
