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
	procReOpenFile  = kernel32.NewProc("ReOpenFile")

	procGetVolumeInformationByHandle = kernel32.NewProc("GetVolumeInformationByHandleW")
	procGetFileInformationByHandleEx = kernel32.NewProc("GetFileInformationByHandleEx")
)

const (
	movefileWriteThrough = 0x8

	errTooManyOpen        syscall.Errno = 4
	errorAccessDenied     syscall.Errno = 5
	errorNotSameDevice    syscall.Errno = 17
	errorSharingViolation syscall.Errno = 32
	errorInvalidParameter syscall.Errno = 87
	errorHandleDiskFull   syscall.Errno = 39
	errorDiskFull         syscall.Errno = 112
	errorDirNotEmpty      syscall.Errno = 145
)

// createPerm keeps the mode from making a new file read-only.
func createPerm(fs.FileMode) fs.FileMode { return 0o666 }

func checkName(name string) error { return windowsName(name) }

func isFull(err error) bool {
	return errors.Is(err, errorDiskFull) || errors.Is(err, errorHandleDiskFull)
}

func isTooManyOpen(err error) bool { return errors.Is(err, errTooManyOpen) }

// isHeld reports whether a file could not be looked at for a reason that may
// pass, not for its name.
func isHeld(err error) bool {
	return errors.Is(err, errorSharingViolation) || errors.Is(err, fs.ErrPermission) // ERROR_ACCESS_DENIED is one
}

func isCrossDevice(err error) bool { return errors.Is(err, errorNotSameDevice) }

func isNotEmpty(err error) bool { return errors.Is(err, errorDirNotEmpty) }

// retry calls fn again for up to a second while a virus scanner or the
// search indexer holds the file, as long as d.wait lasts.
func retry(d *folder, fn func() error) error {
	start := time.Now()
	deadline := start.Add(min(time.Second, *d.wait))
	delay := 5 * time.Millisecond
	for {
		err := fn()
		if !errors.Is(err, errorAccessDenied) && !errors.Is(err, errorSharingViolation) {
			return err
		}
		if time.Now().After(deadline) {
			*d.wait -= time.Since(start) // it was in vain
			return err
		}
		time.Sleep(delay)
		if delay < 100*time.Millisecond {
			delay *= 2
		}
	}
}

// moveNoReplace uses MoveFileEx without MOVEFILE_REPLACE_EXISTING, which
// fails when there is something. Unless syncDirs sees to it later, it also
// has MOVEFILE_WRITE_THROUGH, which returns only once the move is on disk.
func moveNoReplace(d *folder, a string, e *folder, b string) error {
	from, err := syscall.UTF16PtrFromString(longPath(filepath.Join(d.path, a)))
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(longPath(filepath.Join(e.path, b)))
	if err != nil {
		return err
	}
	flags := uintptr(movefileWriteThrough)
	if movesWait(d) && movesWait(e) {
		flags = 0
	}
	return retry(d, func() error {
		r, _, en := procMoveFileExW.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), flags)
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
	clearReadOnly(p)
	return retry(d, func() error { return syscall.DeleteFile(p) })
}

// clearReadOnly is for DeleteFile and RemoveDirectory, which refuse what is
// marked read-only. Explorer marks folders with a custom look like that.
func clearReadOnly(p *uint16) {
	if at, err := syscall.GetFileAttributes(p); err == nil && at&syscall.FILE_ATTRIBUTE_READONLY != 0 {
		syscall.SetFileAttributes(p, at&^syscall.FILE_ATTRIBUTE_READONLY)
	}
}

func removeDir(d *folder, name string) error {
	p, err := syscall.UTF16PtrFromString(longPath(filepath.Join(d.path, name)))
	if err != nil {
		return err
	}
	err = syscall.RemoveDirectory(p)
	if errors.Is(err, errorAccessDenied) || errors.Is(err, errorSharingViolation) {
		clearReadOnly(p)
		err = retry(d, func() error { return syscall.RemoveDirectory(p) })
	}
	return err
}

// changeTime is 0: Go's FileInfo does not have it on Windows.
func changeTime(fs.FileInfo) int64 { return 0 }

func fileNumber(fs.FileInfo) (dev, ino uint64) { return 0, 0 }

func stableNumbers(*os.File) bool { return false }

func setModTime(f *os.File, t time.Time) error {
	ft := syscall.NsecToFiletime(t.UnixNano())
	return syscall.SetFileTime(syscall.Handle(f.Fd()), nil, nil, &ft)
}

// syncRead flushes a file that is open for reading. That needs a handle for
// writing, which ReOpenFile makes without a path. It fails while a program
// that does not share the file has it open, and for read-only files.
func syncRead(f *os.File) error {
	h, err := forWriting(f, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(h)
	return syscall.FlushFileBuffers(h)
}

// forWriting opens an open file or folder once more, for writing.
func forWriting(f *os.File, flags uintptr) (syscall.Handle, error) {
	r, _, en := procReOpenFile.Call(f.Fd(), syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, flags)
	h := syscall.Handle(r)
	if h == syscall.InvalidHandle {
		if en == syscall.Errno(0) {
			return h, syscall.EINVAL
		}
		return h, en
	}
	return h, nil
}

// movesWait reports whether moves in a folder are durable only after
// syncDirs. That is so on local NTFS drives, where one flush of the folder
// does for all of them, and each move that writes through costs a flush of
// the drive. Other file systems take the flush of a folder and do nothing
// (MS-FSA 2.1.5.7, note 80), so there each move writes through.
func movesWait(d *folder) bool {
	wait, ok := d.lazy[d.path]
	if !ok {
		wait = flushesFolders(d)
		d.lazy[d.path] = wait
	}
	return wait
}

func flushesFolders(d *folder) bool {
	f, err := d.root.Open(".")
	if err != nil {
		return false
	}
	defer f.Close()
	var name [32]uint16
	if r, _, _ := procGetVolumeInformationByHandle.Call(f.Fd(), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&name)), uintptr(len(name))); r == 0 || syscall.UTF16ToString(name[:]) != "NTFS" {
		return false
	}
	// A server's drive has the name of the file system there. This fails for
	// local files, and only for them with this error.
	const fileRemoteProtocolInfo = 13
	var info [64]uint32 // larger than FILE_REMOTE_PROTOCOL_INFO in any version
	r, _, en := procGetFileInformationByHandleEx.Call(f.Fd(), fileRemoteProtocolInfo, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r != 0 || en != errorInvalidParameter {
		return false
	}
	h, err := forWriting(f, syscall.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		return false
	}
	syscall.CloseHandle(h)
	return true
}

// needNotSync reports whether an error that keeps a folder from being
// opened for syncDirs is none: if no move there relies on it.
func (l *local) needNotSync(p string, err error) bool {
	return !l.lazy[filepath.Join(l.path, filepath.FromSlash(p))] && !errors.Is(err, fs.ErrNotExist)
}

// openForSync opens a folder for writing, which its flush asks for.
func openForSync(d *folder) (f *os.File, err error) {
	err = retry(d, func() error {
		r, err := d.root.Open(".")
		if err != nil {
			return err
		}
		defer r.Close()
		h, err := forWriting(r, syscall.FILE_FLAG_BACKUP_SEMANTICS)
		if err == nil {
			f = os.NewFile(uintptr(h), d.path)
		}
		return err
	})
	return f, err
}

// syncFolder makes the names in a folder durable.
func syncFolder(f *os.File) error { return f.Sync() }

func flushAll(list []flushFile) []error { return flushEach(list) }

// longPath gives an absolute path the \\?\ prefix. That lifts the old limit
// of 260 characters, and keeps Windows from dropping dots and spaces at the
// end of a name, which would make it that of another file.
func longPath(p string) string {
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return p
	}
	if strings.HasPrefix(p, `\\`) {
		return `\\?\UNC\` + p[2:]
	}
	return `\\?\` + p
}
