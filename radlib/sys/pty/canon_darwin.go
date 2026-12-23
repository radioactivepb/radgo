package pty

import "syscall"

const (
	ioctlGetattr = syscall.TIOCGETA
	tICANON      = syscall.ICANON
)
