package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32        = syscall.NewLazyDLL("kernel32.dll")
	procMoveFileExW = kernel32.NewProc("MoveFileExW")
)

const (
	movefileReplaceExisting = 0x1
	movefileWriteThrough    = 0x8

	errorAccessDenied     syscall.Errno = 5
	errorSharingViolation syscall.Errno = 32
)

// retryFor is how long a rename refused for a sharing violation or access
// denied (a scanner or indexer holding the target) is retried.
const retryFor = time.Second

// replace renames from over to with MoveFileEx(REPLACE_EXISTING |
// WRITE_THROUGH): os.Rename leaves out WRITE_THROUGH, so the move could
// still be in the cache when it returns.
func replace(from, to string) error {
	deadline := time.Now().Add(retryFor)
	delay := 5 * time.Millisecond
	for {
		err := moveFileEx(from, to, movefileReplaceExisting|movefileWriteThrough)
		if err == nil {
			return nil
		}
		if !errors.Is(err, errorAccessDenied) && !errors.Is(err, errorSharingViolation) || time.Now().After(deadline) {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
		}
		time.Sleep(delay)
		if delay < 100*time.Millisecond {
			delay *= 2
		}
	}
}

func moveFileEx(from, to string, flags uintptr) error {
	f, err := syscall.UTF16PtrFromString(longPath(from))
	if err != nil {
		return err
	}
	t, err := syscall.UTF16PtrFromString(longPath(to))
	if err != nil {
		return err
	}
	r, _, e := procMoveFileExW.Call(uintptr(unsafe.Pointer(f)), uintptr(unsafe.Pointer(t)), flags)
	if r != 0 {
		return nil
	}
	if e == syscall.Errno(0) {
		e = syscall.EINVAL
	}
	return e
}

// longPath makes p absolute and, past the old 260-character limit, gives
// it the \\?\ prefix, as os.Rename does for its own calls.
func longPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if len(abs) < 248 || strings.HasPrefix(abs, `\\?\`) {
		return abs
	}
	if strings.HasPrefix(abs, `\\`) {
		return `\\?\UNC\` + abs[2:]
	}
	return `\\?\` + abs
}

// syncDir does nothing on Windows: a folder cannot be opened for
// FlushFileBuffers without backup privileges, and MOVEFILE_WRITE_THROUGH
// already waits for the move to reach the disk.
func syncDir(string) error { return nil }
