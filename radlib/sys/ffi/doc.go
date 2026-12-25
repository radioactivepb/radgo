// Package ffi calls C functions in system libraries from pure Go, without
// cgo. On macOS, Go binaries already link libSystem
// dynamically, so dlopen and dlsym can be imported with
// //go:cgo_import_dynamic, and calls run on the system stack through the
// runtime's libc call path (syscall.syscall6).
//
// Calls go through a small assembly trampoline that loads the full C
// argument registers (8 integer and 8 floating-point on arm64; 6 and 8 on
// amd64) plus stack slots, and captures integer and floating-point results.
//
// 32-bit arguments and results: a C float parameter takes Frame.Float32,
// not Frame.Float (the callee reads only the low 32 bits, so a double
// there is a different number), and a C float result is
// Frame.Float32Result. Frame.Int32 and Frame.Uint32 add int and unsigned
// int arguments, sign- or zero-extended, and Frame.Int32Result and
// Frame.Uint32Result read int results, whose upper register bits the
// callee may leave undefined. These work the same on every backend.
//
// Limitations: Int, Bool and Stack arguments occupy 8-byte stack slots.
// Apple's arm64 ABI packs stack arguments smaller than 8 bytes: Float32,
// Int32 and Uint32 follow that rule (two in a row share a slot), but an
// 8- or 16-bit argument on the stack (char, short, bool) must be packed
// by hand with Frame.Stack. Variadic float arguments are promoted to
// double by C, so they take Frame.Float; on darwin/arm64 a variadic int
// also goes through Frame.Stack (a full 8-byte slot), not Frame.Int32.
//
// For the common case of Objective-C asking an object questions and
// telling it things, Stub is a C function that answers from replies set
// ahead of time and records calls for Go to read afterwards, without a
// thread switch (see stub_darwin.go). C calls Go code through
// NewCallback (see Callbacks below).
//
// Variadic arguments: on darwin/arm64 every variadic argument goes on the
// stack (Frame.Stack), unlike the generic AAPCS64 that linux/arm64 uses;
// on amd64 and linux/arm64 they go in registers as usual (the amd64
// trampoline sets AL to 8).
//
// Structs: on arm64 a homogeneous float aggregate of up to four doubles
// (CGRect, CGPoint, CGSize) is passed in consecutive float registers and
// returned in F. On amd64 a struct larger than 16 bytes is passed in
// memory (its words as stack slots) and returned through a hidden pointer
// passed as the first integer argument. On linux/arm64 a struct larger
// than 16 bytes (other than such an aggregate) is passed as a pointer to
// a copy, an ordinary integer argument, and returned through the address
// given to Frame.IndirectResult, which goes in x8; darwin/arm64 cannot
// pass x8.
//
// # Callbacks
//
// NewCallback (design in CALLBACKS.md) returns a C function pointer that
// runs a Go function, on darwin/arm64, darwin/amd64, linux/amd64 and
// linux/arm64. C never runs Go code: the
// call is handed to a goroutine and the calling thread waits for the
// results (two thread switches per call). The handler therefore runs
// on a goroutine, not on the calling thread, and must not wait for
// anything that needs that thread (on macOS, the main thread when
// AppKit calls back there), nor call into a library that holds a lock
// while it calls back: the handler is on another thread, so even a
// recursive lock deadlocks. The handler sees the argument registers
// and sets the result registers (CallbackArgs), a panic in it is
// recovered (Callback.Err), and at most MaxCallbacks are live at once.
// On linux/386 NewCallback returns an error matching
// errors.ErrUnsupported. On Windows, which has no backend here, use
// syscall.NewCallback.
//
// # Panics
//
// Call panics when the call cannot be made (the error Frame.Call would
// have returned); use Frame.Call to get the error instead. MustSym panics
// when the symbol is missing.
//
// # State
//
// Stub, SetStubReply, SetStubNotify, SetStubTrigger and StubCalls share
// one process-global table of replies and recorded calls: it belongs to
// the process, not to one caller, so code that uses Stub must not assume
// it is isolated from other code in the same process doing the same. The
// MaxCallbacks callback slots are shared by the whole process in the same
// way.
//
// # Linux
//
// EXPERIMENTAL, WORK IN PROGRESS: the Linux backend is not ready for use in
// applications. The conditions it is built and tested under are listed
// in package sys/ffi/dynlink ("Requirements and testing"): linux/amd64,
// linux/arm64 and linux/386, glibc 2.34 or later, the Go releases in
// dynlink.Verified. It has been live-tested only on linux/amd64 with Mesa's
// software drivers (llvmpipe EGL/GLES and lavapipe Vulkan), not on GPU
// hardware; linux/arm64 has run under qemu-aarch64 user-mode emulation and,
// with cgo only, on GitHub's arm64 Linux machines; never with a GPU driver.
// Other Linux architectures have no backend.
//
// On linux/arm64 calls follow the generic AAPCS64 (not Apple's variant):
// x0-x7 and d0-d7 as on darwin/arm64, every stack argument in its own
// 8-byte slot, variadic arguments in registers, and Frame.IndirectResult
// for x8.
//
// On Linux (amd64, arm64 and 386) the package has the darwin API plus
// Frame.Errno, Int64 and Int64Result, which pass and read 64-bit
// integers the same way on both, but it needs a dynamic loader, which a
// static Go binary does not have: a program that calls C must also link
// package sys/ffi/dynlink, with
//
//	import _ "git.radon.win/radon/radgo/radlib/sys/ffi/dynlink"
//
// Until then Open and Call fail with ErrNoLoader, and the program stays a
// static, cgo-free binary. Only GPU programs are meant to link dynlink;
// see its documentation for what it does to the binary. Calls run through
// runtime.cgocall, so a C call that blocks hands its P to another thread.
//
// On linux/386 calls follow the i386 System V ABI (cdecl) as glibc uses
// it: every argument goes on the stack in 4-byte slots, so Int, Ptr and
// Float32 take one slot and Float and Int64 two (low half first); at most
// 32 slots. Integer results are in R0 (EAX) and R1 (EDX); a float or
// double result comes from the x87 register st0 into F[0], widened to a
// double. Every struct result, however small, is returned through a
// hidden pointer: add it first with Ptr (the callee pops it). Structs
// passed by pointer work as on amd64.
//
// # Status
//
// Stable: on macOS inside the compatibility promise (API.md, "Stability
// and experimental packages"), except for what is marked Experimental:
// Stub, StubCall, StubReply, StubCalls, SetStubReply, SetStubNotify and
// SetStubTrigger, which exist for radui's macOS backend. The Linux backend
// is outside the promise as a whole (see "Linux" above), also where it has
// the same names.
//
// A new Go release can break the package, on every system: it calls C
// through functions of the Go runtime that are not public.
//
// Live tests (live_darwin_test.go and callback_darwin_test.go), with
// callbacks (NewCallback) and 32-bit float and integer arguments and
// results, run on GitHub's Macs (Apple silicon) and have passed on a real
// Mac (Apple silicon, macOS 27). Intel Macs (amd64) are compiled and
// vetted only. The darwin/arm64 packing of arguments on the stack is
// checked only at frame level.
// The Linux backend (linux/amd64, linux/arm64 and linux/386) is
// experimental and is live-tested by sys/ffi/dynlink's tests: glibc's
// libc and libm on all three; on linux/amd64 and linux/arm64 also a
// hand-assembled register recorder; on linux/amd64 also Vulkan on
// lavapipe, and EGL with GLES 2 on llvmpipe (surfaceless platform,
// pbuffer, glClearColor, glUniform4f, glReadPixels), with fake cgo and
// real cgo. linux/arm64 runs under qemu-aarch64 user-mode emulation
// (glibc 2.39), with fake cgo and real cgo, and on GitHub's arm64
// machines with real cgo only. These need the libraries installed and
// skip without them.
// On other systems the package is empty, so nothing runs there.
package ffi
