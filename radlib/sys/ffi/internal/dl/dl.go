// Package dl holds the addresses of the dynamic loader's functions on
// Linux. Package sys/ffi/dynlink fills them in from its init function;
// package sys/ffi reads them on every Open, Sym and Call. They are written
// once, before main runs, and only read afterwards, so no locking is
// needed. Zero means no loader is linked into the program, which sys/ffi
// reports as ErrNoLoader.
//
// EXPERIMENTAL, WORK IN PROGRESS: part of the experimental Linux backend of
// sys/ffi and sys/ffi/dynlink.
package dl

// Dlopen, Dlsym and Dlerror are the addresses of libc's dlopen, dlsym and
// dlerror, callable through sys/ffi's trampoline.
var Dlopen, Dlsym, Dlerror uintptr

// ErrnoLocation is the address of libc's __errno_location, which the
// trampoline calls to clear and read errno around each call.
var ErrnoLocation uintptr

// Loader names what provides the loader: "fake cgo" (CGO_ENABLED=0) or
// "cgo" (CGO_ENABLED=1); "" when none is linked.
var Loader string
