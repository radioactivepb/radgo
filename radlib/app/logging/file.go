package logging

import (
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/privilege"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/sys/flock"
)

// Defaults for FileOptions.
const (
	// DefaultMaxSize is the size, in bytes, past which a File rotates
	// when FileOptions.MaxSize is 0: 10 MiB.
	DefaultMaxSize = 10 << 20
	// DefaultMaxFiles is how many old files are kept when
	// FileOptions.MaxFiles is 0.
	DefaultMaxFiles = 5
)

// ErrClosed is returned by the methods of a File after Close.
var ErrClosed = errors.New("logging: file closed")

// FileOptions configure OpenFile. A nil *FileOptions, and every zero
// field, means the default.
type FileOptions struct {
	// MaxSize is the size in bytes a file may reach: a Write that would
	// take a non-empty file past it rotates first. 0 means
	// DefaultMaxSize; negative means no size limit. A single Write larger
	// than MaxSize still goes whole into a new file. With several
	// processes writing, a file can pass MaxSize by what the others write
	// at the same moment.
	MaxSize int64

	// MaxAge rotates the file at the first Write after it has been in use
	// this long (measured from when it was started, kept as the
	// modification time of name.lock). 0 means no age limit.
	MaxAge time.Duration

	// MaxFiles is how many old files are kept: name.1 (the newest) to
	// name.MaxFiles. 0 means DefaultMaxFiles; negative keeps none, so
	// rotating deletes the old contents.
	MaxFiles int

	// Compress gzips each old file when it is rotated out (name.1.gz).
	// The compression runs inside Write, holding the lock, so that Write
	// takes longer (around a tenth of a second for 10 MiB).
	Compress bool

	// Perm is the permission of new files (before the umask). 0 means
	// 0600: logs often hold things other users should not read. A missing
	// directory is created with 0700.
	Perm fs.FileMode
}

// File is an io.WriteCloser that appends to a log file and rotates it.
// It is safe for concurrent use, also by several processes on the same
// path; see the package documentation.
type File struct {
	path string
	opt  FileOptions
	now  func() time.Time // time.Now; tests replace it

	mu     sync.Mutex
	f      *os.File    // the current log file
	fi     os.FileInfo // f's identity, for os.SameFile
	lock   *os.File    // path + ".lock"
	born   time.Time   // when f was started
	closed bool
}

// DefaultPath is the usual place for an application's log file:
// app.log in the application's log folder from sys/dirs (dirs.App.LogDir).
// app should be a plain name, such as "myapp".
func DefaultPath(app string) string {
	return filepath.Join(dirs.Default().App(app).LogDir(), app+".log")
}

// OpenFile opens the log file at path for appending, creating it and its
// directory if needed, together with the lock file path + ".lock".
//
// Inside a sys/elevate helper process OpenFile returns an error: the
// helper runs with administrator rights and logs to stderr only (new in
// 0.3).
func OpenFile(path string, opt *FileOptions) (*File, error) {
	if err := privilege.RefuseHelper("logging"); err != nil {
		return nil, err
	}
	l := &File{path: path, now: time.Now}
	if opt != nil {
		l.opt = *opt
	}
	if l.opt.MaxSize == 0 {
		l.opt.MaxSize = DefaultMaxSize
	}
	if l.opt.MaxFiles == 0 {
		l.opt.MaxFiles = DefaultMaxFiles
	}
	if l.opt.Perm == 0 {
		l.opt.Perm = 0o600
	}
	if path == "" {
		return nil, errors.New("logging: empty path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, l.opt.Perm)
	if err != nil {
		return nil, err
	}
	l.lock = lock
	if err := l.open(); err != nil {
		lock.Close()
		return nil, err
	}
	return l, nil
}

// open (re)opens the file at l.path, closing l.f first. A file it
// creates resets the age: the lock file's time is set to now.
func (l *File) open() error {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
	var f *os.File
	var err error
	created := false
	// Another File may rename the log away between the two opens: then
	// try creating it again.
	for range 10 {
		f, err = openAppend(l.path, true, l.opt.Perm)
		created = err == nil
		if errors.Is(err, fs.ErrExist) {
			f, err = openAppend(l.path, false, 0)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			break
		}
	}
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.fi = f, fi
	if created {
		l.touch()
	} else if li, err := l.lock.Stat(); err == nil {
		l.born = li.ModTime()
	} else {
		l.born = l.now()
	}
	return nil
}

// touch records now as the start of the current file.
func (l *File) touch() {
	l.born = l.now()
	os.Chtimes(l.lock.Name(), l.born, l.born) // only MaxAge depends on it
}

// Write appends p to the log file, rotating it first if p would take it
// past MaxSize or it is older than MaxAge. If rotating fails, p is still
// written to the current file and the rotation error is returned with
// n == len(p).
func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, ErrClosed
	}
	size, err := l.follow()
	var rerr error
	if err == nil && size > 0 && l.due(size, len(p)) {
		rerr = l.rotate(false)
	}
	if l.f == nil {
		if err == nil {
			err = rerr
		}
		return 0, err
	}
	n, err := l.f.Write(p)
	if err == nil {
		err = rerr
	}
	return n, err
}

// due reports whether a file of size bytes must rotate before n more.
func (l *File) due(size int64, n int) bool {
	if l.opt.MaxSize > 0 && size+int64(n) > l.opt.MaxSize {
		return true
	}
	return l.opt.MaxAge > 0 && l.now().Sub(l.born) >= l.opt.MaxAge
}

// follow makes l.f the file at l.path again if another process rotated
// or removed it, and returns that file's size.
func (l *File) follow() (int64, error) {
	fi, err := os.Stat(l.path)
	if err == nil && l.f != nil && os.SameFile(fi, l.fi) {
		return fi.Size(), nil
	}
	if err := l.open(); err != nil {
		return 0, err
	}
	fi, err = l.f.Stat()
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

// Rotate starts a new file now, if the current one is not empty,
// whatever its size and age: for a "start a fresh log" command or a
// SIGHUP handler.
func (l *File) Rotate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return ErrClosed
	}
	size, err := l.follow()
	if err != nil {
		return err
	}
	if size == 0 {
		return nil
	}
	return l.rotate(true)
}

// rotate moves the current file to name.1 and opens a new one, under the
// lock file's exclusive lock. If another process rotated first, it only
// follows that rotation (unless forced, as by Rotate).
func (l *File) rotate(force bool) (err error) {
	if err := flock.Lock(l.lock, flock.Exclusive); err != nil {
		return err
	}
	defer flock.Unlock(l.lock)
	fi, serr := os.Stat(l.path)
	if serr != nil || !os.SameFile(fi, l.fi) {
		// Rotated (or removed) by someone else since follow.
		if err := l.open(); err != nil || !force {
			return err
		}
		// A forced rotation that finds a new file already started by
		// someone else has nothing left to do if it is still empty.
		if fi, err := l.f.Stat(); err == nil && fi.Size() == 0 {
			return nil
		}
	}
	// Our file must be closed before it is renamed on Windows; whatever
	// happens, end with a file open at l.path.
	l.f.Close()
	l.f = nil
	defer func() {
		if l.f == nil {
			if oerr := l.open(); err == nil {
				err = oerr
			}
		}
	}()
	if l.opt.MaxFiles < 0 {
		return os.Remove(l.path)
	}
	// The file is first moved aside to name.rotating, and only then are
	// the old files shifted, so that a rename that fails (on Windows,
	// while another process has the log open) leaves every old file in
	// place. A name.rotating left by a crash, or by a rotation that could
	// not be undone, is shifted in first.
	rot := l.path + ".rotating"
	if _, err := os.Lstat(rot); err == nil {
		if err := l.shiftIn(rot); err != nil {
			return err
		}
	}
	if err := rename(l.path, rot); err != nil {
		return err
	}
	if err := l.shiftIn(rot); err != nil {
		// Put the file back, unless another process has started a new
		// one at the path meanwhile: then the next rotation shifts
		// name.rotating in.
		if _, serr := os.Lstat(l.path); errors.Is(serr, fs.ErrNotExist) {
			rename(rot, l.path)
		}
		return err
	}
	return l.open()
}

// rename is os.Rename; tests replace it to make renames fail.
var rename = os.Rename

// shiftIn moves name.1 to name.2 and so on, dropping the oldest past
// MaxFiles, then renames src to name.1 and compresses it if asked. The
// shift is skipped when name.1 is already free, so that retrying after
// the last rename failed does not drop another old file.
func (l *File) shiftIn(src string) error {
	if l.exists(l.backup(1)) || l.exists(l.backup(1)+".gz") {
		n := l.opt.MaxFiles
		for i := n; i >= 1; i-- {
			for _, ext := range [...]string{"", ".gz"} {
				old := l.backup(i) + ext
				var err error
				if i == n {
					err = os.Remove(old)
				} else {
					err = rename(old, l.backup(i+1)+ext)
				}
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
	}
	if err := rename(src, l.backup(1)); err != nil {
		return err
	}
	if l.opt.Compress {
		return compress(l.backup(1), l.opt.Perm)
	}
	return nil
}

func (l *File) exists(name string) bool {
	_, err := os.Lstat(name)
	return !errors.Is(err, fs.ErrNotExist)
}

func (l *File) backup(i int) string { return l.path + "." + strconv.Itoa(i) }

// compress replaces name with name.gz, through name.gz.tmp.
func compress(name string, perm fs.FileMode) (err error) {
	src, err := os.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := name + ".gz.tmp"
	dst, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			dst.Close()
			os.Remove(tmp)
		}
	}()
	zw := gzip.NewWriter(dst)
	zw.Name = filepath.Base(name)
	if _, err = io.Copy(zw, src); err != nil {
		return err
	}
	if err = zw.Close(); err != nil {
		return err
	}
	if err = dst.Sync(); err != nil {
		return err
	}
	if err = dst.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, name+".gz"); err != nil {
		return err
	}
	src.Close() // Windows cannot remove an open file
	return os.Remove(name)
}

// Sync commits the current file to stable storage (os.File.Sync). Write
// alone already survives a crash of the program, not of the machine.
func (l *File) Sync() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return ErrClosed
	}
	if l.f == nil {
		return nil
	}
	return l.f.Sync()
}

// Close closes the file. Later calls return ErrClosed.
func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return ErrClosed
	}
	l.closed = true
	var err error
	if l.f != nil {
		err = l.f.Close()
		l.f = nil
	}
	if cerr := l.lock.Close(); err == nil {
		err = cerr
	}
	return err
}
