// Package ffi calls C functions in system libraries from pure Go, without
// cgo. It is darwin-only: Go binaries there already link libSystem
// dynamically, so dlopen and dlsym can be imported with
// //go:cgo_import_dynamic, and calls run on the system stack through the
// runtime's libc call path (syscall.syscall6).
//
// Calls go through a small assembly trampoline that loads the full C
// argument registers (8 integer and 8 floating-point on arm64; 6 and 8 on
// amd64) plus stack slots, and captures integer and floating-point results.
//
// Limitations: stack arguments occupy 8-byte slots. Apple's arm64 ABI packs
// stack arguments smaller than 8 bytes, so a function that takes more than
// eight integer arguments, some of them narrower than 64 bits, needs those
// packed by hand with Frame.Stack.
//
// C must not call back into Go. For the common case of Objective-C asking
// an object questions and telling it things, Stub is a C function that
// answers from replies set ahead of time and records calls for Go to read
// afterwards (see stub_darwin.go).
//
// Variadic arguments: on darwin/arm64 every variadic argument goes on the
// stack (Frame.Stack), unlike the generic AAPCS64; on amd64 they go in
// registers as usual (the trampoline sets AL to 8).
//
// Structs: on arm64 a homogeneous float aggregate of up to four doubles
// (CGRect, CGPoint, CGSize) is passed in consecutive float registers and
// returned in F. On amd64 a struct larger than 16 bytes is passed in
// memory (its words as stack slots) and returned through a hidden pointer
// passed as the first integer argument.
//
// Status: live tests (live_darwin_test.go) pass on macOS 27 on
// darwin/arm64 and on darwin/amd64 under Rosetta.
package ffi

import (
	"errors"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

//go:linkname syscall_syscall6 syscall.syscall6
func syscall_syscall6(fn, a1, a2, a3, a4, a5, a6 uintptr) (r1, r2 uintptr, err syscall.Errno)

// Assembly symbols; see trampoline_darwin_*.s and dl_darwin.s.
var (
	trampolineABI0               uintptr
	libc_dlopen_trampoline_addr  uintptr
	libc_dlsym_trampoline_addr   uintptr
	libc_dlerror_trampoline_addr uintptr
)

func trampoline()

//go:cgo_import_dynamic libc_dlopen dlopen "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_dlerror dlerror "/usr/lib/libSystem.B.dylib"

// dlopen modes.
const (
	RTLD_LAZY   = 0x1
	RTLD_NOW    = 0x2
	RTLD_LOCAL  = 0x4
	RTLD_GLOBAL = 0x8
)

// RTLD_DEFAULT searches every loaded image in dlsym.
const RTLD_DEFAULT = ^uintptr(1) // (void *)-2

const (
	maxInt   = 8
	maxFloat = 8
	maxStack = 16
)

// Frame holds the arguments and results of one C call. Its layout is shared
// with the assembly trampolines; do not reorder fields.
//
// R0 and R1 are whole registers. For a result narrower than 64 bits (int,
// OSStatus, BOOL, bool) only the low bits are defined: convert with
// int32(f.R0), or test f.R0&0xff for a BOOL. On arm64 a struct result of
// more than 16 bytes that is not four or fewer doubles (CGAffineTransform)
// is returned through a pointer in x8, which Frame cannot pass.
//
// Calls run on the calling goroutine's thread, in a system call as far
// as the scheduler is concerned, so a long C call (an event loop) ties up
// that thread but not the program.
type Frame struct {
	fn     uintptr           // 0
	ints   [maxInt]uintptr   // 8
	floats [maxFloat]float64 // 72
	nstack uintptr           // 136
	stack  [maxStack]uintptr // 144
	R0, R1 uintptr           // 272, 280: integer results (x0/x1, rax/rdx)
	F      [4]float64        // 288: float results (d0-d3, xmm0-xmm1)

	ni, nf int
	err    error

	// keep holds the pointers given to Ptr, so that what they point to
	// stays alive until Call returns.
	keep  [maxInt + maxStack]unsafe.Pointer
	nkeep int
}

// intRegs is the number of integer argument registers on this platform.
var intRegs = func() int {
	if runtime.GOARCH == "amd64" {
		return 6
	}
	return 8
}()

// Reset clears the frame for reuse.
func (f *Frame) Reset() { *f = Frame{} }

// Int adds an integer or pointer argument. Arguments past the last integer
// register go to the stack.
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
// frame keeps it alive until Call returns. A pointer added any other way
// (Int or Stack with a uintptr) gets neither guarantee.
func (f *Frame) Ptr(p unsafe.Pointer) *Frame {
	escapes(p)
	if f.nkeep < len(f.keep) {
		f.keep[f.nkeep] = p
		f.nkeep++
	}
	return f.Int(uintptr(p))
}

// escapes makes p escape to the heap in the compiler's escape analysis.
// Without it, a variable whose address only reaches C as a uintptr may
// be put on the goroutine stack, which is copied elsewhere when it grows:
// C would then read or write the old copy. The store never happens.
func escapes(p unsafe.Pointer) {
	if escapeSink.never {
		escapeSink.p = p
	}
}

var escapeSink struct {
	never bool
	p     unsafe.Pointer
}

// Bool adds a C bool / Objective-C BOOL argument.
func (f *Frame) Bool(v bool) *Frame {
	if v {
		return f.Int(1)
	}
	return f.Int(0)
}

// Float adds a double argument. Arguments past the last float register go
// to the stack.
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
	return f
}

// Call invokes fn with the arguments added so far and stores the results
// in R0, R1 and F.
func (f *Frame) Call(fn uintptr) error {
	if f.err != nil {
		return f.err
	}
	if fn == 0 {
		return errors.New("ffi: call of nil function")
	}
	f.fn = fn
	if testHookCall != nil {
		testHookCall()
	}
	syscall_syscall6(trampolineABI0, uintptr(unsafe.Pointer(f)), 0, 0, 0, 0, 0)
	runtime.KeepAlive(f)
	return nil
}

// testHookCall, set only by tests, runs inside Frame.Call once the
// arguments are in the frame, just before the C call: a test grows the
// stack there to check that pointer arguments do not go stale.
var testHookCall func()

// Call is a convenience for functions that take only integer arguments and
// return an integer or pointer. As with syscall.Syscall, a pointer passed
// as uintptr(unsafe.Pointer(p)) written in the call itself is moved to
// the heap and kept alive until Call returns; a uintptr computed earlier
// is not.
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
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(nil), p+uintptr(n))) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n))
}

// Library is a handle returned by dlopen.
type Library uintptr

// Open loads a dynamic library or framework binary.
func Open(path string, mode int) (Library, error) {
	if strings.IndexByte(path, 0) >= 0 {
		return 0, errors.New("ffi: dlopen: path contains NUL")
	}
	p := CString(path)
	h, _, _ := syscall_syscall6(libc_dlopen_trampoline_addr, uintptr(unsafe.Pointer(&p[0])), uintptr(mode), 0, 0, 0, 0)
	runtime.KeepAlive(p)
	if h == 0 {
		return 0, errors.New("ffi: dlopen " + path + ": " + dlerror())
	}
	return Library(h), nil
}

// Sym looks up a symbol in the library.
func (l Library) Sym(name string) (uintptr, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return 0, errors.New("ffi: dlsym: name contains NUL")
	}
	p := CString(name)
	h, _, _ := syscall_syscall6(libc_dlsym_trampoline_addr, uintptr(l), uintptr(unsafe.Pointer(&p[0])), 0, 0, 0, 0)
	runtime.KeepAlive(p)
	if h == 0 {
		return 0, errors.New("ffi: dlsym " + name + ": " + dlerror())
	}
	return h, nil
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
	p, _, _ := syscall_syscall6(libc_dlerror_trampoline_addr, 0, 0, 0, 0, 0, 0)
	return GoString(p)
}

// Deref reads a pointer-sized value at address p, such as a C global
// variable found with Sym.
func Deref(p uintptr) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(nil), p))
}
