// Package fontfile reads font files into memory for the packages that draw
// with them, so that a process holds a file once however many of them, and
// however many of an app's themes, use it.
//
// Nothing is kept for good: a File is shared as long as something holds it,
// and then collected as any other memory. What stays is one small record for
// each path ever read.
//
// Files are read, not mapped, except those that cannot change while a
// program runs (see sealed and Map). A mapped file that is cut short ends
// the program that reads it (SIGBUS) on Unix, and one that is written to
// changes under it; on Windows a mapped file cannot be replaced or deleted,
// which would keep the system from updating fonts. A file is closed as soon
// as it is read.
package fontfile

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"weak"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// File is one version of a font file in memory. It is not to be changed.
type File struct {
	Fonts *sfnt.Collection
	Info  fs.FileInfo // of the file at the time it was read
}

// slot is where the File of a path is found again. Its lock is held while
// the file is read, so that goroutines that want it at once read it once.
type slot struct {
	mu   sync.Mutex
	file weak.Pointer[File]
}

var (
	slotsMu sync.Mutex
	slots   = map[string]*slot{}
)

// Read returns the font file at path, which it reads unless some part of the
// program holds the File of an earlier call and the file is still the same.
// The content is of one version of the file: one that is written to
// meanwhile is read again. Errors are those of the file system, or say that
// the content is not a font. Read is safe for concurrent use.
func Read(path string) (*File, error) { return load(path, sealed(path)) }

// Map is Read for a file that is only ever replaced, never written to or cut
// short in place. On Linux and macOS its content is mapped, so that only the
// parts in use take memory.
func Map(path string) (*File, error) { return load(path, true) }

func load(path string, mapped bool) (*File, error) {
	slotsMu.Lock()
	s := slots[path]
	if s == nil {
		s = &slot{}
		slots[path] = s
	}
	slotsMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	fh, info, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	if f := s.file.Value(); f != nil && Same(f.Info, info) {
		return f, nil
	}
	var b []byte
	if mapped {
		b, _ = mapFile(path, fh, info) // read below where it cannot be mapped
	}
	if b == nil {
		if b, info, err = readAll(fh, info); err != nil {
			return nil, err
		}
	}
	fonts, err := sfnt.ParseCollection(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f := &File{Fonts: fonts, Info: info}
	s.file = weak.Make(f)
	return f, nil
}

// file is what readAll needs of an *os.File.
type file interface {
	io.ReaderAt
	Stat() (fs.FileInfo, error)
	Name() string
}

// readAll returns the content of f and its state when it was read. info is
// the state before.
func readAll(f file, info fs.FileInfo) ([]byte, fs.FileInfo, error) {
	for range 4 {
		if int64(int(info.Size())) != info.Size() {
			return nil, nil, &fs.PathError{Op: "read", Path: f.Name(), Err: errors.New("file too large")}
		}
		b := make([]byte, info.Size())
		n, err := f.ReadAt(b, 0)
		if err != nil && err != io.EOF {
			return nil, nil, err
		}
		b = b[:n]
		now, err := f.Stat()
		if err != nil {
			return nil, nil, err
		}
		if Same(info, now) {
			return b, now, nil
		}
		info = now // written to while it was read
	}
	return nil, nil, &fs.PathError{Op: "read", Path: f.Name(), Err: errors.New("file is being written to")}
}

// Open opens the font file at path for reading, without waiting for a
// writer where it is a FIFO, and refuses what is not a file with content.
func Open(path string) (*os.File, fs.FileInfo, error) {
	f, err := openFile(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && info.Mode()&(fs.ModeDir|fs.ModeNamedPipe|fs.ModeDevice|fs.ModeCharDevice|fs.ModeSocket) != 0 {
		err = &fs.PathError{Op: "read", Path: path, Err: errors.New("not a regular file")}
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// Same reports whether a and b, from Open or File.Info, are of the same file
// in the same version, as far as the file system tells.
func Same(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// sealed reports whether the file at path cannot change while the program
// runs: macOS's own fonts, which lie on its sealed system volume. There a
// colour emoji font of close to 200 MB is used for a few glyphs.
func sealed(path string) bool {
	return runtime.GOOS == "darwin" && strings.HasPrefix(filepath.Clean(path), "/System/Library/Fonts/")
}
