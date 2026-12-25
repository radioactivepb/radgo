//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package testutil

import (
	"syscall"
	"time"
)

// processTime returns the processor time the process has used, or -1.
func processTime() time.Duration {
	var r syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
		return -1
	}
	return time.Duration(r.Utime.Nano() + r.Stime.Nano())
}
