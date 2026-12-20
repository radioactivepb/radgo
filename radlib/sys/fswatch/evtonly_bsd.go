//go:build freebsd || netbsd || openbsd || dragonfly

package fswatch

import "syscall"

const openFlags = syscall.O_RDONLY
