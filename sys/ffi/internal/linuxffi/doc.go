// Package linuxffi is a SKETCH, not a supported package: a prototype of
// a Linux backend for sys/ffi, written to de-risk calling libvulkan.so.1
// from pure Go (CGO_ENABLED=0) for the radui GPU renderer. See radui-go
// gfx/gpu/DESIGN.md, "Vulkan without cgo", for the findings.
//
// On Linux a Go program built without cgo is static and owns its threads:
// the runtime creates them with clone(2) and points the thread pointer
// (FS on amd64) at its own TLS block. glibc code needs a glibc thread
// control block on every thread that runs it (errno, the stack guard at
// %fs:0x28, malloc arenas, pthread_self). This package therefore does
// what runtime/cgo does, in Go assembly ("fake cgo"):
//
//   - //go:cgo_import_dynamic makes the internal linker emit PT_INTERP
//     and DT_NEEDED libc.so.6, so ld.so loads glibc and sets up the main
//     thread's TCB before the Go runtime starts;
//   - _cgo_init is non-nil, so the runtime leaves FS alone and keeps g in
//     the executable's static TLS block, next to glibc's TCB;
//   - runtime.iscgo is true, so every new M is a pthread made by
//     x_cgo_thread_start (pthread_create with all signals blocked during
//     creation, as runtime/cgo does);
//   - calls go through runtime.cgocall, so a C call that blocks (a fence
//     wait, a present) releases its P like a system call and does not
//     stall the scheduler or a stop-the-world.
//
// The runtime symbols used (iscgo, set_crosscall2, cgocall, _cgo_*) are
// the ones the Go runtime keeps linkname-accessible for
// github.com/ebitengine/purego ("hall of shame" comments in
// runtime/cgo.go and runtime/cgocall.go, Go 1.24).
//
// Scope of the sketch: linux/amd64 only, no callbacks from C into Go,
// no cgo builds (the files are !cgo). Other platforms build an empty
// package.
package linuxffi
