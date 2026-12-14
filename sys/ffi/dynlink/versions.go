//go:build linux && (amd64 || arm64 || 386)

package dynlink

// Verified lists the Go releases (major.minor) whose runtime the shim has
// been checked against with rc-check.sh, all tests passing (go1.24.7,
// go1.25.0, go1.26.0 and go1.27.0 on 2026-12-09, lavapipe 25.2.8; again
// with go1.24.7, go1.25.0, go1.26.12 and go1.27.0 on 2026-12-12, adding
// the EGL/GLES 2 test on Mesa 25.2.8 llvmpipe, Ubuntu 24.04, glibc 2.39;
// on linux/386, GOARCH=386 go test ./sys/ffi/... with go1.24.7, go1.25.0,
// go1.26.12 and go1.27.5 on 2026-12-13: libc and libm only, as there is
// no 32-bit Vulkan driver; on linux/arm64 under qemu-aarch64,
// GOARCH=arm64 go test ./sys/ffi/... with go1.24.7, go1.25.0, go1.26.12
// and go1.27.5 on 2026-12-14: libc, libm and the register recorder).
var Verified = []string{"go1.24", "go1.25", "go1.26", "go1.27"}
