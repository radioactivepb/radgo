//go:build darwin || (linux && amd64)

package ffi

import (
	"math"
	"runtime"
)

// packStack4 reports whether 4-byte arguments on the stack are packed
// into 4-byte slots, as Apple's arm64 ABI does (each stack argument is
// aligned to its own size). The System V amd64 ABI gives every stack
// argument an 8-byte slot.
const packStack4 = runtime.GOOS == "darwin" && runtime.GOARCH == "arm64"

// Float32 adds a C float argument. Arguments past the last float register
// go to the stack. Use Float32, not Float, for a C float parameter: the
// callee reads only the low 32 bits of the register or slot, so a float64
// there is read as a different number.
//
// On darwin/arm64 two float32 or int32 stack arguments in a row share one
// 8-byte slot, as the ABI packs them; a Stack, Int, Ptr, Bool or Float
// argument after them starts a new slot.
func (f *Frame) Float32(v float32) *Frame {
	bits := math.Float32bits(v)
	if f.nf < maxFloat {
		// The trampoline loads the whole 64-bit register; the callee
		// reads the low 32 bits as the float. The high bits are zero.
		f.floats[f.nf] = math.Float64frombits(uint64(bits))
		f.nf++
		return f
	}
	return f.stack4(bits, uintptr(bits))
}

// Int32 adds a C int (int32_t) argument, sign-extended to the register
// width. Arguments past the last integer register go to the stack; see
// Float32 for how darwin/arm64 packs them.
func (f *Frame) Int32(v int32) *Frame {
	if f.ni < intRegs {
		return f.Int(uintptr(int64(v)))
	}
	return f.stack4(uint32(v), uintptr(int64(v)))
}

// Uint32 adds a C unsigned int (uint32_t) argument, zero-extended to the
// register width. Arguments past the last integer register go to the
// stack; see Float32 for how darwin/arm64 packs them.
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

// ResultFloat32 returns float result i (0 for a function that returns a
// C float) as a float32: the low 32 bits of F[i]. The upper bits of the
// register are undefined, so F[i] itself is not the value.
//
// On arm64 a struct of up to four floats comes back one per register, in
// ResultFloat32(0) to ResultFloat32(3). On amd64 two floats share a
// register: a struct { float x, y; } has x in ResultFloat32(0) and y in
// the high half of F[0].
func (f *Frame) ResultFloat32(i int) float32 {
	return math.Float32frombits(uint32(math.Float64bits(f.F[i])))
}

// ResultInt32 returns the integer result as a C int (int32_t): the low 32
// bits of R0. The callee may leave the upper bits of the register
// undefined, so convert R0 this way rather than reading it whole.
func (f *Frame) ResultInt32() int32 { return int32(f.R0) }

// ResultUint32 returns the integer result as a C unsigned int (uint32_t):
// the low 32 bits of R0.
func (f *Frame) ResultUint32() uint32 { return uint32(f.R0) }
