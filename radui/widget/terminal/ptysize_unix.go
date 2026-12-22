//go:build unix

package terminal

import (
	"os"
	"syscall"
	"unsafe"
)

// ptyReadable reports whether f, a pty's master side, holds output not
// yet read.
func ptyReadable(f *os.File) bool {
	if f == nil {
		return false
	}
	rc, err := f.SyscallConn()
	if err != nil {
		return false
	}
	var n int32
	rc.Control(func(fd uintptr) {
		syscall.Syscall(syscall.SYS_IOCTL, fd, fionread, uintptr(unsafe.Pointer(&n)))
	})
	return n > 0
}
