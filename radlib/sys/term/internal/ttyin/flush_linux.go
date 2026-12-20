//go:build linux && (386 || amd64 || arm || arm64 || loong64 || riscv64 || s390x)

package ttyin

import "syscall"

// tcflsh is TCFLSH from asm-generic/ioctls.h; package syscall does not
// define it on every architecture.
const tcflsh = 0x540B

// flushInput drops input the terminal has received but no one has read,
// as tcflush(fd, TCIFLUSH) does.
func flushInput(fd int) {
	syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tcflsh, 0) // 0 is TCIFLUSH
}
