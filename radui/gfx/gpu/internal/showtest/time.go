//go:build linux && (amd64 || arm64)

package main

import (
	"syscall"
	"time"
	"unsafe"
)

// monotonic returns the time of the clock that compositors use.
func monotonic() time.Duration {
	var t syscall.Timespec
	syscall.RawSyscall(syscall.SYS_CLOCK_GETTIME, 1, uintptr(unsafe.Pointer(&t)), 0)
	return time.Duration(t.Nano())
}

// processTime returns the processor time that this process has used,
// without the helper's.
func processTime() time.Duration {
	var u syscall.Rusage
	syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
