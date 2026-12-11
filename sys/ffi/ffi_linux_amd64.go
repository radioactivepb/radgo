//go:build linux && amd64

// Linux backend notes (the package documentation is in doc.go). On Linux
// (amd64, experimental) it has the darwin API plus Frame.Errno, but it
// needs a dynamic loader, which a static Go binary does not have: a
// program that calls C must also link package sys/ffi/dynlink, with
//
//	import _ "git.radon.win/radon/radlib-go/sys/ffi/dynlink"
//
// Until then Open and Call fail with ErrNoLoader, and the program stays a
// static, cgo-free binary. Only GPU programs are meant to link dynlink;
// see its documentation for what it does to the binary (dynamically
// linked against glibc, no -race in v1, pinned Go versions).
//
// Calls run through runtime.cgocall: on the thread's system stack (a
// pthread stack), and as a system call for the scheduler, so a C call
// that blocks hands its P to another thread.
//
// C must not call back into Go.

package ffi

import (
	"errors"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/sys/ffi/internal/dl"
)

//go:linkname runtime_cgocall runtime.cgocall
//go:noescape
func runtime_cgocall(fn uintptr, arg unsafe.Pointer) int32

func trampoline()

var trampolineABI0 uintptr // set by trampoline_linux_amd64.s

// ErrNoLoader is returned when sys/ffi/dynlink is not linked in.
var ErrNoLoader = errors.New("ffi: no dynamic loader in this program; import _ \"git.radon.win/radon/radlib-go/sys/ffi/dynlink\"")

// dlopen modes (glibc values).
const (
	RTLD_LAZY   = 0x1
	RTLD_NOW    = 0x2
	RTLD_LOCAL  = 0x0
	RTLD_GLOBAL = 0x100
)

// RTLD_DEFAULT searches the global scope in Sym.
const RTLD_DEFAULT = Library(0)

const (
	maxInt   = 8 // the darwin layout; six are used on amd64
	intRegs  = 6
	maxFloat = 8
	maxStack = 16
)

// Frame holds the arguments and results of one C call. Its layout up to
// F is the darwin one and is shared with the assembly trampoline.
type Frame struct {
	fn      uintptr           // 0
	ints    [maxInt]uintptr   // 8
	floats  [maxFloat]float64 // 72
	nstack  uintptr           // 136
	stack   [maxStack]uintptr // 144
	R0, R1  uintptr           // 272, 280: RAX, RDX
	F       [4]float64        // 288: XMM0, XMM1
	errnoFn uintptr           // 320: __errno_location
	errno   int32             // 328: errno after the call

	ni, nf int
	err    error

	// half is set when the last stack slot holds one 4-byte argument
	// and its upper half is free for the next (darwin/arm64 only).
	half bool

	// keep holds the pointers given to Ptr, so that what they point to
	// stays alive until Call returns.
	keep  [intRegs + maxStack]unsafe.Pointer
	nkeep int
}

// Reset clears the frame for reuse.
func (f *Frame) Reset() { *f = Frame{} }

// Int adds an integer argument. Arguments past the sixth go to the stack.
func (f *Frame) Int(v uintptr) *Frame {
	if f.ni < intRegs {
		f.ints[f.ni] = v
		f.ni++
		return f
	}
	return f.Stack(v)
}

// Ptr adds a pointer argument. What p points to is moved to the heap, so
// that a growing goroutine stack cannot move it before the call, and the
// frame keeps it alive until Call returns. A pointer added as a uintptr
// with Int or Stack gets neither guarantee.
func (f *Frame) Ptr(p unsafe.Pointer) *Frame {
	escapes(p)
	if f.nkeep < len(f.keep) {
		f.keep[f.nkeep] = p
		f.nkeep++
	}
	return f.Int(uintptr(p))
}

// escapes makes p escape to the heap in escape analysis (as on darwin).
// The store never happens.
func escapes(p unsafe.Pointer) {
	if escapeSink.never {
		escapeSink.p = p
	}
}

var escapeSink struct {
	never bool
	p     unsafe.Pointer
}

// Bool adds a C bool argument.
func (f *Frame) Bool(v bool) *Frame {
	if v {
		return f.Int(1)
	}
	return f.Int(0)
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

// Errno is the C errno of the thread right after the last Call. The
// trampoline sets errno to 0 before calling and reads it back on the
// same thread, so it belongs to this call only.
func (f *Frame) Errno() syscall.Errno { return syscall.Errno(f.errno) }

// Call invokes fn with the arguments added so far and stores the results
// in R0, R1, F and Errno.
func (f *Frame) Call(fn uintptr) error {
	if f.err != nil {
		return f.err
	}
	if fn == 0 {
		return errors.New("ffi: call of nil function")
	}
	if dl.ErrnoLocation == 0 {
		return ErrNoLoader
	}
	f.fn = fn
	f.errnoFn = dl.ErrnoLocation
	runtime_cgocall(trampolineABI0, unsafe.Pointer(f))
	runtime.KeepAlive(f)
	return nil
}

// Call is a convenience for functions that take only integer arguments
// and return an integer or pointer. As with syscall.Syscall, a pointer
// passed as uintptr(unsafe.Pointer(p)) written in the call itself is
// moved to the heap and kept alive until Call returns; a uintptr
// computed earlier is not.
//
//go:uintptrescapes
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

// CString returns a NUL-terminated copy of s on the Go heap. Keep the
// returned slice alive while C uses it. C sees s only up to its first
// NUL byte, if it has one.
func CString(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// GoString copies a NUL-terminated C string.
func GoString(p uintptr) string {
	if p == 0 {
		return ""
	}
	b := addr(p)
	n := 0
	for *(*byte)(unsafe.Add(b, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(b), n))
}

// Library is a handle returned by dlopen.
type Library uintptr

// Open loads a shared library with the system's dlopen.
func Open(path string, mode int) (Library, error) {
	if strings.IndexByte(path, 0) >= 0 {
		return 0, errors.New("ffi: dlopen: path contains NUL")
	}
	if dl.Dlopen == 0 {
		return 0, ErrNoLoader
	}
	p := CString(path)
	var f Frame
	if err := f.Ptr(unsafe.Pointer(&p[0])).Int(uintptr(mode)).Call(dl.Dlopen); err != nil {
		return 0, err
	}
	if f.R0 == 0 {
		return 0, errors.New("ffi: dlopen " + path + ": " + dlerror())
	}
	return Library(f.R0), nil
}

// Sym looks up a symbol in the library.
func (l Library) Sym(name string) (uintptr, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return 0, errors.New("ffi: dlsym: name contains NUL")
	}
	if dl.Dlsym == 0 {
		return 0, ErrNoLoader
	}
	p := CString(name)
	var f Frame
	if err := f.Int(uintptr(l)).Ptr(unsafe.Pointer(&p[0])).Call(dl.Dlsym); err != nil {
		return 0, err
	}
	if f.R0 == 0 {
		return 0, errors.New("ffi: dlsym " + name + ": " + dlerror())
	}
	return f.R0, nil
}

// MustSym is Sym that panics on failure, for symbols that always exist.
func (l Library) MustSym(name string) uintptr {
	p, err := l.Sym(name)
	if err != nil {
		panic(err)
	}
	return p
}

func dlerror() string {
	var f Frame
	if f.Call(dl.Dlerror) != nil {
		return "unknown error"
	}
	return GoString(f.R0)
}

// Deref reads a pointer-sized value at address p, such as a C global
// variable found with Sym.
func Deref(p uintptr) uintptr {
	return *(*uintptr)(addr(p))
}
