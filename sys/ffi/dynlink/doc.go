// Package dynlink gives a Linux program a dynamic loader so that package
// sys/ffi can call C, as the GPU renderer needs for libvulkan.so.1. Link
// it with a blank import from GPU code only:
//
//	import _ "git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink"
//
// EXPERIMENTAL, WORK IN PROGRESS: the loader hook is experimental and not ready for use in applications.
//
// Status: experimental, linux/amd64 and linux/386. Accepted by the lead PM on
// 2026-12-08 on four conditions (radlib PLAN.md, Browser readiness 7):
// it lives only inside sys/ffi; a cgo variant exists; Go versions are
// pinned; only GPU binaries are affected.
//
// With CGO_ENABLED=0 (the default for radlib and radui) it works like
// runtime/cgo, written in Go assembly ("fake cgo"):
//
//   - //go:cgo_import_dynamic makes Go's internal linker emit PT_INTERP and
//     DT_NEEDED libc.so.6, so ld.so loads glibc and sets up the main
//     thread's TCB before the Go runtime starts;
//   - _cgo_init is set, so the runtime leaves the thread pointer alone and
//     keeps g in the executable's static TLS block next to glibc's TCB,
//     and it sets g0's real stack bounds (as _cgo_set_stacklo does);
//   - runtime.iscgo is true, so every new M is a detached pthread made by
//     x_cgo_thread_start (signals blocked while it is created, EAGAIN
//     retried as runtime/cgo does).
//
// With CGO_ENABLED=1 the package uses real cgo instead (the escape hatch
// if a Go release breaks the runtime internals the shim relies on).
//
// What linking it means:
//
//   - The binary is dynamically linked against glibc (glibc 2.34 or later,
//     where dlopen is in libc.so.6). musl is not supported in v1. On 386
//     the libc functions with more than one symbol version are bound to
//     their current versions (libc_linux_386.go).
//   - No -race for GPU binaries in v1: the race detector needs cgo on
//     Linux. sys/ffi itself can be race-tested with CGO_ENABLED=1.
//   - Go versions are pinned: the shim depends on runtime internals that
//     Go keeps reachable for github.com/ebitengine/purego but does not
//     support. A Go release without a verified entry in versions.go fails
//     the version test, and Go 1.28 or later fails to compile, unless
//     built with -tags ffi_unverified_go (used by rc-check.sh).
//   - On 386 the binary needs the i386 loader /lib/ld-linux.so.2 (Debian/
//     Ubuntu: libc6:i386), and -buildmode=pie does not link with
//     CGO_ENABLED=0 (Go needs external linking for a 386 PIE); the
//     default exe mode works. The package's own 386 tests build only with
//     -tags dynlink386; internal/run386 runs them, or skips with a reason
//     when the loader is missing.
//   - Callbacks from C into Go are not supported.
//   - Signals that land on threads C created (driver threads) are
//     handled through the runtime's extra M, as with cgo; nothing masks
//     signals.
//
// Packages that do not link dynlink stay static and cgo-free; deps_test.go
// checks that nothing else in radlib-go imports it.
//
// Experimental: the dynamic loader hook for GPU code on Linux; live tests need a Vulkan driver.
package dynlink
