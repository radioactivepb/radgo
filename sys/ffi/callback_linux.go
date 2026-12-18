//go:build linux && (amd64 || arm64 || 386)

package ffi

import (
	"syscall"
	"unsafe"
)

const (
	futexWaitPrivate = 128 // FUTEX_WAIT | FUTEX_PRIVATE_FLAG
	futexWakePrivate = 129 // FUTEX_WAKE | FUTEX_PRIVATE_FLAG
)

// cbStart has nothing to set up: futexes need no initialization.
func cbStart() {}

// cbWait sleeps until *p is no longer val, or a wake or signal ends the
// wait early; the caller checks again. It is a blocking system call, so
// the goroutine's P goes to other goroutines meanwhile.
func cbWait(p *uint32, val uint32) {
	syscall.Syscall6(syscall.SYS_FUTEX, uintptr(unsafe.Pointer(p)), futexWaitPrivate, uintptr(val), 0, 0, 0)
}

// cbWake wakes the thread sleeping on the 32-bit word at p.
func cbWake(p uintptr) {
	syscall.RawSyscall6(syscall.SYS_FUTEX, p, futexWakePrivate, 1, 0, 0, 0)
}
