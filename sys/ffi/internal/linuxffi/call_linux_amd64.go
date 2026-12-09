//go:build linux && amd64 && !cgo

package linuxffi

import (
	"errors"
	"runtime"
	"unsafe"
)

//go:linkname runtime_cgocall runtime.cgocall
//go:noescape
func runtime_cgocall(fn uintptr, arg unsafe.Pointer) int32

func trampoline()

// Set by call_linux_amd64.s.
var trampolineABI0, dlopenAddr, dlsymAddr, dlerrorAddr uintptr

const (
	maxInt   = 6
	maxFloat = 8
	maxStack = 16
)

// Frame holds the arguments and results of one C call. The layout is
// sys/ffi's (darwin) Frame, shared with the assembly trampoline.
type Frame struct {
	fn     uintptr           // 0
	ints   [8]uintptr        // 8 (six used on amd64)
	floats [maxFloat]float64 // 72
	nstack uintptr           // 136
	stack  [maxStack]uintptr // 144
	R0, R1 uintptr           // 272, 280: RAX, RDX
	F      [4]float64        // 288: XMM0, XMM1

	ni, nf int
	err    error
}

// Int adds an integer or pointer argument.
func (f *Frame) Int(v uintptr) *Frame {
	if f.ni < maxInt {
		f.ints[f.ni] = v
		f.ni++
		return f
	}
	return f.Stack(v)
}

// Float adds a double argument.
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
		f.err = errors.New("linuxffi: too many stack arguments")
		return f
	}
	f.stack[f.nstack] = v
	f.nstack++
	return f
}

// Call runs fn with the arguments added so far, through runtime.cgocall:
// on the M's system stack (a pthread stack), with the P released for the
// duration as for a blocking system call.
func (f *Frame) Call(fn uintptr) error {
	if f.err != nil {
		return f.err
	}
	if fn == 0 {
		return errors.New("linuxffi: call of nil function")
	}
	f.fn = fn
	runtime_cgocall(trampolineABI0, unsafe.Pointer(f))
	runtime.KeepAlive(f)
	return nil
}

// Call is a convenience for integer and pointer arguments and result.
func Call(fn uintptr, args ...uintptr) uintptr {
	f := new(Frame)
	for _, a := range args {
		f.Int(a)
	}
	if err := f.Call(fn); err != nil {
		panic(err)
	}
	return f.R0
}

// dlopen modes.
const (
	RTLD_LAZY   = 0x1
	RTLD_NOW    = 0x2
	RTLD_GLOBAL = 0x100
)

// Library is a dlopen handle.
type Library uintptr

func cstr(s string) []byte { b := make([]byte, len(s)+1); copy(b, s); return b }

// GoString copies a NUL-terminated C string.
func GoString(p uintptr) string {
	if p == 0 {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(nil), p+uintptr(n))) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n))
}

func dlerr() error {
	if p := Call(dlerrorAddr); p != 0 {
		return errors.New(GoString(p))
	}
	return errors.New("unknown dl error")
}

// Open loads a shared library with ld.so's dlopen.
func Open(path string, mode int) (Library, error) {
	p := cstr(path)
	h := Call(dlopenAddr, uintptr(unsafe.Pointer(&p[0])), uintptr(mode))
	runtime.KeepAlive(p)
	if h == 0 {
		return 0, dlerr()
	}
	return Library(h), nil
}

// Sym looks up a symbol.
func (l Library) Sym(name string) (uintptr, error) {
	p := cstr(name)
	a := Call(dlsymAddr, uintptr(l), uintptr(unsafe.Pointer(&p[0])))
	runtime.KeepAlive(p)
	if a == 0 {
		return 0, dlerr()
	}
	return a, nil
}
