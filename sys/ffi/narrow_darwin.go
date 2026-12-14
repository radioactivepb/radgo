package ffi

import "math"

// Float32 adds a C float argument. Use Float32, not Float, for a C float
// parameter: the callee reads only the low 32 bits of the register or
// stack slot, so a double there is read as a different number. Arguments
// past the last float register go to the stack, placed as for Int32
// (packed two to a slot on darwin/arm64). A variadic C function takes
// floats promoted to double: use Float.
func (f *Frame) Float32(v float32) *Frame {
	bits := math.Float32bits(v)
	if f.nf < maxFloat {
		// The trampoline loads the whole 64-bit register; the callee
		// reads the low 32 bits. The high bits are zero.
		f.floats[f.nf] = math.Float64frombits(uint64(bits))
		f.nf++
		return f
	}
	return f.stack4(bits, uintptr(bits))
}

// Float32Result is a C float result: the low half of F[0] (s0 on arm64,
// XMM0 on amd64). The upper bits of the register are undefined, so F[0]
// itself is not the value. Further float results of a struct of floats
// are read the same way from F[1] to F[3] on arm64 (one per register),
// and from the high half of F[0] and F[1] on amd64 (two per register).
func (f *Frame) Float32Result() float32 {
	return math.Float32frombits(uint32(math.Float64bits(f.F[0])))
}
