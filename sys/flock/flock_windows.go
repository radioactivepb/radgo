package flock

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx = kernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x1
	lockfileExclusiveLock   = 0x2

	errorLockViolation syscall.Errno = 33  // ERROR_LOCK_VIOLATION
	errorNotLocked     syscall.Errno = 158 // ERROR_NOT_LOCKED
)

// lockOffset is the one byte that is locked: far past any real end of
// file, so the mandatory Windows lock never blocks reads or writes of the
// contents (see the package doc). It is a valid signed 64-bit offset.
const lockOffset uint64 = 1 << 62

func lock(f *os.File, mode Mode, wait bool) error {
	var flags uintptr
	if mode == Exclusive {
		flags |= lockfileExclusiveLock
	}
	if !wait {
		flags |= lockfileFailImmediately
	}
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var lerr error
	err = conn.Control(func(h uintptr) {
		// os.File handles are synchronous, so without
		// LOCKFILE_FAIL_IMMEDIATELY LockFileEx waits for the lock.
		r, _, e := procLockFileEx.Call(h, flags, 0, 1, 0, uintptr(unsafe.Pointer(lockRange())))
		if r == 0 {
			lerr = e
			if lerr == syscall.Errno(0) {
				lerr = syscall.EINVAL
			}
		}
	})
	if err != nil {
		return err
	}
	if lerr == errorLockViolation {
		return ErrLocked
	}
	return lerr
}

func unlock(f *os.File) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var uerr error
	err = conn.Control(func(h uintptr) {
		r, _, e := procUnlockFileEx.Call(h, 0, 1, 0, uintptr(unsafe.Pointer(lockRange())))
		if r == 0 {
			uerr = e
			if uerr == syscall.Errno(0) {
				uerr = syscall.EINVAL
			}
		}
	})
	if err != nil {
		return err
	}
	if uerr == errorNotLocked {
		// Unlocking a file that holds no lock is not an error, as with
		// flock(2) on Unix.
		return nil
	}
	return uerr
}

func lockRange() *syscall.Overlapped {
	return &syscall.Overlapped{Offset: uint32(lockOffset & 0xFFFFFFFF), OffsetHigh: uint32(lockOffset >> 32)}
}
