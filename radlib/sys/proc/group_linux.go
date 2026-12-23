//go:build linux

package proc

import (
	"syscall"
	"unsafe"
)

// waitHead waits until the child pid has exited, without reaping it
// (waitid with WNOWAIT), and reports whether it could. The zombie then
// still holds its PID and process group ID until cmd.Wait reaps it.
func waitHead(pid int) bool {
	const pPID = 1     // P_PID
	var info [128]byte // siginfo_t
	for {
		_, _, e := syscall.Syscall6(syscall.SYS_WAITID, pPID, uintptr(pid),
			uintptr(unsafe.Pointer(&info[0])), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		switch e {
		case 0:
			return true
		case syscall.EINTR:
			continue
		default:
			return false
		}
	}
}
