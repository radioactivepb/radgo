//go:build linux && (mips || mipsle || mips64 || mips64le)

package ttyin

// tcflsh is TCFLSH from arch/mips/include/uapi/asm/ioctls.h.
const tcflsh = 0x5407
