//go:build linux && !(mips || mipsle || mips64 || mips64le || ppc64 || ppc64le)

package ttyin

// tcflsh is TCFLSH from asm-generic/ioctls.h; package syscall does not
// define it on every architecture.
const tcflsh = 0x540B
