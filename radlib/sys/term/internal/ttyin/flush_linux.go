package ttyin

import "syscall"

// flushInput drops input the terminal has received but no one has read,
// as tcflush(fd, TCIFLUSH) does.
func flushInput(fd int) {
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tcflsh, 0) // 0 is TCIFLUSH
}
