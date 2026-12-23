// Package dynlink gives a Linux program a dynamic loader so that package
// sys/ffi can call C, as the GPU renderer needs for libvulkan.so.1. Link
// it with a blank import from GPU code only:
//
//	import _ "git.radon.win/radon/radgo/radlib/sys/ffi/dynlink"
//
// EXPERIMENTAL, WORK IN PROGRESS: the loader hook is experimental and not ready for use in applications.
// It stays outside the compatibility promise because the fake-cgo
// shim relies on Go runtime internals that Go does not support. The
// conditions it is built and tested under are listed in "Requirements
// and testing" below.
//
// Status: experimental, linux/amd64, linux/arm64 and linux/386. Accepted by the lead PM on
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
//     where dlopen is in libc.so.6; on arm64 the interpreter is
//     /lib/ld-linux-aarch64.so.1). musl is not supported in v1. On 386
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
//   - Callbacks from C into Go: sys/ffi's NewCallback (EXPERIMENTAL)
//     works with fake cgo and real cgo alike. It hands each call to a
//     goroutine instead of running Go on the C thread, so it adds no
//     dependence on runtime internals.
//   - Signals that land on threads C created (driver threads) are
//     handled through the runtime's extra M, as with cgo; nothing masks
//     signals.
//
// Packages that do not link dynlink stay static and cgo-free; deps_test.go
// checks that nothing else in radlib-go imports it.
//
// # Requirements and testing
//
// These are facts about what is built and tested, not a promise that
// applications may rely on it (see the status line above).
//
//   - Platform: linux/amd64, linux/arm64 and linux/386, with glibc 2.34
//     or later (the first release with dlopen in libc.so.6). Tested on
//     glibc 2.39 (Ubuntu 24.04). CI's ffi-live job also runs the EGL/GLES
//     and Vulkan tests on Debian bookworm (glibc 2.36, Mesa 22.3). Not
//     musl, and no other architecture. On every other system sys/ffi
//     and this package are empty, so code that calls ffi.Open needs its
//     own build tags.
//   - linux/arm64 (radlib-go#120) has run under qemu-aarch64 user-mode
//     emulation (QEMU 8.2, Ubuntu's libc6-arm64-cross glibc 2.39 as the
//     sysroot) and, with real cgo only, on GitHub's arm64 Linux machines;
//     never with a GPU driver, and never with fake cgo on an arm64
//     machine. Under qemu: libc and libm calls, the register recorder,
//     threads, GC, signals and stack moves, with fake cgo and real cgo.
//     rc-check.sh runs these when qemu-aarch64-static and the sysroot are
//     installed.
//   - Go releases: those in Verified, by major.minor (any patch release),
//     each checked with rc-check.sh: the sys/ffi tests with fake cgo and
//     real cgo, including the live libc, libm, Vulkan (lavapipe) and
//     EGL/GLES 2 (llvmpipe, surfaceless) tests on linux/amd64, and libc
//     and libm on linux/386. go.mod's minimum is go1.24, the first
//     verified release.
//   - A new Go release is checked with rc-check.sh when its first release
//     candidate lands, then added to Verified and the compile guard moved
//     to the release after it.
//   - On an unverified release the failure is loud and early. With
//     CGO_ENABLED=0, Go 1.28 or later does not compile: the build stops at
//     guard_go1.28.go with "undefined:
//     fake_cgo_not_verified_for_this_Go_release_see_rc_check_sh", unless
//     built with -tags ffi_unverified_go (for rc-check.sh only). With
//     either setting, TestGoVersion fails for a release not in Verified.
//   - With CGO_ENABLED=1 the package uses runtime/cgo, which depends on no
//     runtime internals; it builds on any Go release and is the fallback
//     if a release breaks the shim (it needs a C toolchain).
//   - A program that uses sys/ffi without linking dynlink builds on every
//     release and stays static; Open and Call return ffi.ErrNoLoader.
//
// Live tests skip when their library is missing; set
// RADLIB_FFI_LIVE=require to make the EGL and Vulkan tests fail instead
// (CI's ffi-live job does, with Mesa installed).
//
// Experimental: the dynamic loader hook for GPU code on Linux; live tests
// need Mesa (libEGL, libGLESv2 and lavapipe Vulkan).
package dynlink
