//go:build linux

package window

import "syscall"

func fdClose(fd int) error { return syscall.Close(fd) }
