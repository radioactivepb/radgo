//go:build linux && (ppc64 || ppc64le)

package ttyin

// tcflsh is TCFLSH from arch/powerpc/include/uapi/asm/ioctls.h.
const tcflsh = 0x2000741f
