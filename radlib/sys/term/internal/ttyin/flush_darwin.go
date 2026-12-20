package ttyin

import (
	"syscall"
	"unsafe"
)

// flushInput drops input the terminal has received but no one has read,
// as tcflush(fd, TCIFLUSH) does.
func flushInput(fd int) {
	which := 1 // FREAD
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), syscall.TIOCFLUSH, uintptr(unsafe.Pointer(&which)))
}
