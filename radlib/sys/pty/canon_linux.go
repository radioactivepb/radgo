//go:build linux && !ppc64 && !ppc64le

package pty

import "syscall"

// Package syscall leaves ICANON out on some architectures. It is 0x2 on
// all of them but the PowerPC ones (include/uapi/asm-generic/termbits.h).
const (
	ioctlGetattr = syscall.TCGETS
	tICANON      = 0x2
)
