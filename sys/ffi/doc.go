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
// Frame.ResultFloat32. Frame.Int32 and Frame.Uint32 add int and unsigned
// int arguments sign- or zero-extended, and Frame.ResultInt32 and
// Frame.ResultUint32 read int results, whose upper register bits the
// callee may leave undefined.
//
// Limitations: Int, Bool and Stack arguments occupy 8-byte stack slots.
// Apple's arm64 ABI packs stack arguments smaller than 8 bytes: Float32,
// Int32 and Uint32 follow that rule (two in a row share a slot), but an
// 8- or 16-bit argument on the stack (char, short, bool) must be packed
// by hand with Frame.Stack. Variadic float arguments are promoted to
// double by C, so they take Frame.Float.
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
// # Panics
//
// Call panics when the call cannot be made (the error Frame.Call would
// have returned); use Frame.Call to get the error instead. MustSym panics
// when the symbol is missing.
//
// # State
//
// Stub, SetStubReply, SetStubNotify and StubCalls share one process-global table of
// replies and recorded calls: it belongs to the process, not to one
// caller, so code that uses Stub must not assume it is isolated from
// other code in the same process doing the same.
//
// # Linux
//
// The linux/amd64 backend may be used by applications within the support
// policy in package sys/ffi/dynlink (linux/amd64, glibc 2.34 or later,
// the Go releases in dynlink.Verified). It stays Experimental: the
// fake-cgo loader relies on Go runtime internals that Go does not
// support, and it has been live-tested only with Mesa's software drivers
// (llvmpipe EGL/GLES and lavapipe Vulkan), not on GPU hardware. Other
// Linux architectures have no backend yet (linux/arm64: radlib-go#120).
//
// On Linux (amd64) the package has the darwin API plus Frame.Errno, but it
// needs a dynamic loader, which a static Go binary does not have: a
// program that calls C must also link package sys/ffi/dynlink, with
//
//	import _ "git.radon.win/radon/radlib-go/sys/ffi/dynlink"
//
// Until then Open and Call fail with ErrNoLoader, and the program stays a
// static, cgo-free binary. Only GPU programs are meant to link dynlink;
// see its documentation for what it does to the binary. Calls run through
// runtime.cgocall, so a C call that blocks hands its P to another thread.
//
// # Status
//
// Experimental: a low-level binding for the packages built on it. Live
// tests (live_darwin_test.go) pass on macOS 27 on darwin/arm64 and on
// darwin/amd64 under Rosetta. The Linux backend (linux/amd64) is live-tested
// by sys/ffi/dynlink's tests: libc, libm float functions, a hand-assembled
// register recorder, Vulkan on lavapipe, and EGL with GLES 2 on llvmpipe
// (surfaceless platform, pbuffer, glClearColor, glUniform4f, glReadPixels),
// with fake cgo and real cgo, under each Go release in dynlink.Verified.
// On other systems the package is empty, so nothing runs there.
package ffi
