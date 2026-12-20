//go:build darwin || (linux && (amd64 || arm64 || 386))

package ffi

// Int32Result is the integer result as a C int (int32_t): the low 32
// bits of R0. The callee may leave the upper bits of a 64-bit register
// undefined, so convert R0 this way rather than reading it whole.
func (f *Frame) Int32Result() int32 { return int32(f.R0) }

// Uint32Result is the integer result as a C unsigned int (uint32_t):
// the low 32 bits of R0.
func (f *Frame) Uint32Result() uint32 { return uint32(f.R0) }
