//go:build windows

package kv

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

	errorLockViolation syscall.Errno = 33 // ERROR_LOCK_VIOLATION
)

// lockOffset is the one byte that is locked. LockFileEx locks are mandatory
// for the range they cover, so the range is far past any real end of file:
// other programs can still read the file, as they can past flock on Unix, and
// the lock only keeps out other Opens. Locking past the end of the file is
// allowed, and the offset is a valid signed 64-bit file offset.
const lockOffset uint64 = 1 << 62

// lockFile takes the lock the way lock_unix.go does: shared or exclusive,
// never waiting, with ErrLocked when another handle (another process, or
// another Open in this one) holds a conflicting lock.
func lockFile(f *os.File, exclusive bool) error {
	flags := uintptr(lockfileFailImmediately)
	if exclusive {
		flags |= lockfileExclusiveLock
	}
	ol := lockRange()
	r, _, err := procLockFileEx.Call(f.Fd(), flags, 0, 1, 0, uintptr(unsafe.Pointer(ol)))
	if r != 0 {
		return nil
	}
	if err == errorLockViolation {
		return ErrLocked
	}
	if err == syscall.Errno(0) {
		err = syscall.EINVAL
	}
	return err
}

// unlockFile drops the lock before the handle is closed: Windows releases
// the locks of a closed handle only when it gets to it.
func unlockFile(f *os.File) {
	procUnlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(lockRange())))
}

func lockRange() *syscall.Overlapped {
	return &syscall.Overlapped{Offset: uint32(lockOffset & 0xFFFFFFFF), OffsetHigh: uint32(lockOffset >> 32)}
}

const fileLocking = true
