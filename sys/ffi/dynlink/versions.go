//go:build linux && amd64

package dynlink

// Verified lists the Go releases (major.minor) whose runtime the shim has
// been checked against with rc-check.sh, all tests passing (go1.24.7,
// go1.25.0, go1.26.0 and go1.27.0 on 2026-12-09, lavapipe 25.2.8; again
// with go1.24.7, go1.25.0, go1.26.12 and go1.27.0 on 2026-12-12, adding
// the EGL/GLES 2 test on Mesa 25.2.8 llvmpipe, Ubuntu 24.04, glibc 2.39).
var Verified = []string{"go1.24", "go1.25", "go1.26", "go1.27"}
