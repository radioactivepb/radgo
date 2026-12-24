package filesync

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32        = syscall.NewLazyDLL("kernel32.dll")
	procMoveFileExW = kernel32.NewProc("MoveFileExW")
	procReOpenFile  = kernel32.NewProc("ReOpenFile")

	procGetVolumeInformationByHandle = kernel32.NewProc("GetVolumeInformationByHandleW")
	procGetFinalPathNameByHandle     = kernel32.NewProc("GetFinalPathNameByHandleW")
)

const (
	movefileWriteThrough = 0x8

	errTooManyOpen        syscall.Errno = 4
	errorAccessDenied     syscall.Errno = 5
	errorNotSameDevice    syscall.Errno = 17
	errorSharingViolation syscall.Errno = 32
	errorWriteProtect     syscall.Errno = 19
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

// isBusy reports whether a file could not be opened or flushed because
// somebody has it open. A file that is being deleted denies access to those
// who open it. In a flush that comes from a file that we may only read, which
// will not change.
func isBusy(err error, flush bool) bool {
	return errors.Is(err, errorSharingViolation) || !flush && errors.Is(err, errorAccessDenied)
}

// isHeld reports whether a file could not be looked at for a reason that may
// pass, not for its name.
func isHeld(err error) bool {
	return errors.Is(err, errorSharingViolation) || errors.Is(err, fs.ErrPermission) // ERROR_ACCESS_DENIED is one
}

func isCrossDevice(err error) bool { return errors.Is(err, errorNotSameDevice) }

func isNotEmpty(err error) bool { return errors.Is(err, errorDirNotEmpty) }

// lstatIn is r.Lstat without the right to read the file. A virus scanner
// holds up the first one who opens a new file for reading, for 7 to 9 ms with
// Microsoft Defender, and r.Lstat does that.
func lstatIn(r *os.Root, name string) (fs.FileInfo, error) {
	// With both of these, os asks for no more than the right to look at
	// attributes. If a later version of Go does not, this is just slower.
	const noAccess = os.O_WRONLY | os.O_RDWR
	f, err := r.OpenFile(name, noAccess|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return r.Lstat(name) // for its error
	}
	defer f.Close()
	return f.Stat()
}

// warmers is how many files a virus scanner is given at once.
const warmers = 8

// checked is how fast a few files open together that no virus scanner has to
// check any more, with much to spare.
const checked = 3 * time.Millisecond

// warm opens the files for a moment, so that a virus scanner checks many of
// them at the same time. That takes about an eighth of the time. If the first
// ones open at once, there is nothing to gain from the others.
func (l *local) warm(ctx context.Context, files []string) {
	first := files[:min(warmers, len(files))]
	start := time.Now()
	l.openAll(ctx, first)
	if time.Since(start) >= checked {
		l.openAll(ctx, files[len(first):])
	}
}

func (l *local) openAll(ctx context.Context, files []string) {
	next := make(chan string)
	var wg sync.WaitGroup
	for range min(warmers, len(files)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range next {
				if d, name, err := l.in(p); err == nil {
					if f, err := d.root.Open(name); err == nil {
						f.Close()
					}
					d.close()
				}
			}
		}()
	}
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		next <- p
	}
	close(next)
	wg.Wait()
}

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
	r, _, en := procReOpenFile.Call(f.Fd(), syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, 0)
	h := syscall.Handle(r)
	if h == syscall.InvalidHandle {
		if en == syscall.Errno(0) {
			return syscall.EINVAL
		}
		return en
	}
	defer syscall.CloseHandle(h)
	return syscall.FlushFileBuffers(h)
}

// movesWait reports whether moves in a folder are durable only after
// syncDirs. That is so on local NTFS drives, where one flush of the folder
// does for all of them, and each move that writes through costs a flush of
// the drive. Other file systems take the flush of a folder and do nothing
// (MS-FSA 2.1.5.7, note 80), so there each move writes through.
func movesWait(d *folder) bool {
	if wait, ok := d.lazy[d.path]; ok {
		return wait
	}
	r, err := d.root.Open(".")
	if err != nil {
		return false // for now
	}
	defer r.Close()
	if !localNTFS(r) {
		d.lazy[d.path] = false
		return false
	}
	f, err := openWritable(d)
	if err != nil && !mayNotWrite(err) {
		return false // for now: perhaps somebody else has it open
	}
	if err == nil {
		f.Close()
	}
	d.lazy[d.path] = err == nil
	return err == nil
}

// mayNotWrite reports whether an error says that we have no right to write
// there, or that nobody can.
func mayNotWrite(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, errorWriteProtect)
}

func localNTFS(f *os.File) bool {
	var name [32]uint16
	if r, _, _ := procGetVolumeInformationByHandle.Call(f.Fd(), 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&name)), uintptr(len(name))); r == 0 || syscall.UTF16ToString(name[:]) != "NTFS" {
		return false
	}
	// A server's drive has the name of the file system there. Only a volume
	// of this machine has a GUID.
	const volumeNameGUID = 1
	r, _, _ := procGetFinalPathNameByHandle.Call(f.Fd(), 0, 0, volumeNameGUID)
	return r != 0
}

// openWritable opens a folder for writing, which its flush asks for.
// ReOpenFile and os.Root do not do that with folders.
func openWritable(d *folder) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(longPath(d.path))
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), d.path)
	// Moves go by the path too, and it may lead to another one by now.
	was, err := d.root.Stat(".")
	if err == nil {
		var is fs.FileInfo
		if is, err = f.Stat(); err == nil && !os.SameFile(was, is) {
			err = ErrChanged
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// needNotSync reports whether an error that keeps a folder from being
// opened for syncDirs is none: if no move there relied on it, and we have no
// right to or know that it has no use.
func (l *local) needNotSync(p string, err error) bool {
	wait, sure := l.lazy[filepath.Join(l.path, filepath.FromSlash(p))]
	return !wait && (mayNotWrite(err) || sure && !errors.Is(err, fs.ErrNotExist))
}

// openForSync opens a folder for its flush, or returns nil if that has no
// use: on other drives, and in folders that we may not write to.
func openForSync(d *folder) (f *os.File, err error) {
	if !movesWait(d) {
		if _, sure := d.lazy[d.path]; sure {
			return nil, nil
		}
	}
	err = retry(d, func() error {
		f, err = openWritable(d)
		return err
	})
	return f, err
}

// syncFolder makes the names in a folder durable. On a write-protected drive
// they are.
func syncFolder(f *os.File) error {
	if err := f.Sync(); !errors.Is(err, errorWriteProtect) {
		return err
	}
	return nil
}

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
