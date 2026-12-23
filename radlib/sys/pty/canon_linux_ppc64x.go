//go:build linux && (ppc64 || ppc64le)

package pty

import "syscall"

// arch/powerpc/include/uapi/asm/termbits.h
const (
	ioctlGetattr = syscall.TCGETS
	tICANON      = 0x100
)
