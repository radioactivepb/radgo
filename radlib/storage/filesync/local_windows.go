package filesync

import (
	"errors"
	"io/fs"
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
	movefileWriteThrough = 0x8

	errorAccessDenied     syscall.Errno = 5
	errorNotSameDevice    syscall.Errno = 17
	errorSharingViolation syscall.Errno = 32
	errorHandleDiskFull   syscall.Errno = 39
	errorDiskFull         syscall.Errno = 112
	errorDirNotEmpty      syscall.Errno = 145
)

const openFlags = 0

// createPerm keeps the mode from making a new file read-only.
func createPerm(fs.FileMode) fs.FileMode { return 0o666 }

func checkName(name string) error { return windowsName(name) }

func isFull(err error) bool {
	return errors.Is(err, errorDiskFull) || errors.Is(err, errorHandleDiskFull)
}

func isCrossDevice(err error) bool { return errors.Is(err, errorNotSameDevice) }

func isNotEmpty(err error) bool { return errors.Is(err, errorDirNotEmpty) }

// retry calls fn again for up to a second while a virus scanner or the
// search indexer holds the file.
func retry(fn func() error) error {
	deadline := time.Now().Add(time.Second)
	delay := 5 * time.Millisecond
	for {
		err := fn()
		if !errors.Is(err, errorAccessDenied) && !errors.Is(err, errorSharingViolation) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(delay)
		if delay < 100*time.Millisecond {
			delay *= 2
		}
	}
}

// moveNoReplace uses MoveFileEx without MOVEFILE_REPLACE_EXISTING, which
// fails when there is something, and with MOVEFILE_WRITE_THROUGH, which
// returns only once the move is on disk.
func moveNoReplace(d *folder, a string, e *folder, b string) error {
	from, err := syscall.UTF16PtrFromString(longPath(filepath.Join(d.path, a)))
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(longPath(filepath.Join(e.path, b)))
	if err != nil {
		return err
	}
	return retry(func() error {
		r, _, en := procMoveFileExW.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), movefileWriteThrough)
		if r != 0 {
			return nil
		}
		if en == syscall.Errno(0) {
			return syscall.EINVAL
		}
		return en
	})
}

func link(d *folder, a string, e *folder, b string) error {
	return os.Link(filepath.Join(d.path, a), filepath.Join(e.path, b))
}

func rename(d *folder, a string, e *folder, b string) error { return moveNoReplace(d, a, e, b) }

func exchange(d *folder, a string, e *folder, b string) error { return errors.ErrUnsupported }

func unlink(d *folder, name string) error {
	p, err := syscall.UTF16PtrFromString(longPath(filepath.Join(d.path, name)))
	if err != nil {
		return err
	}
	// DeleteFile refuses a read-only file.
	if at, err := syscall.GetFileAttributes(p); err == nil && at&syscall.FILE_ATTRIBUTE_READONLY != 0 {
		syscall.SetFileAttributes(p, at&^syscall.FILE_ATTRIBUTE_READONLY)
	}
	return retry(func() error { return syscall.DeleteFile(p) })
}

func removeDir(d *folder, name string) error {
	p, err := syscall.UTF16PtrFromString(longPath(filepath.Join(d.path, name)))
	if err != nil {
		return err
	}
	return retry(func() error { return syscall.RemoveDirectory(p) })
}

// changeTime is 0: Go's FileInfo does not have it on Windows.
func changeTime(fs.FileInfo) int64 { return 0 }

func fileNumber(fs.FileInfo) (dev, ino uint64) { return 0, 0 }

func stableNumbers(*os.File) bool { return false }

func setModTime(f *os.File, t time.Time) error {
	ft := syscall.NsecToFiletime(t.UnixNano())
	return syscall.SetFileTime(syscall.Handle(f.Fd()), nil, nil, &ft)
}

// syncRead does nothing: FlushFileBuffers needs a file open for writing.
func syncRead(*os.File) {}

// syncFolder does nothing: MOVEFILE_WRITE_THROUGH has seen to it.
func syncFolder(*os.Root) error { return nil }

// longPath gives a path past the old limit of 260 characters the \\?\
// prefix.
func longPath(p string) string {
	if len(p) < 248 || strings.HasPrefix(p, `\\?\`) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}
