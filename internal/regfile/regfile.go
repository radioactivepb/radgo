// Package regfile opens files whose names come from a folder that others
// can write to, or from a document. os.Open waits on a named pipe until
// something writes to it, and no context ends that wait; Open refuses
// everything but regular files.
package regfile

import (
	"errors"
	"io/fs"
	"os"
)

// ErrNotRegular is what Open returns, in a *fs.PathError, for a folder, a
// named pipe, a device or a socket.
var ErrNotRegular = errors.New("not a regular file")

// Open opens the regular file at path for reading. It follows symbolic
// links. It looks at the file before it opens it, because opening some
// devices has effects of its own, and again after, because the file may
// have been replaced in between.
func Open(path string) (*os.File, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, notRegular(path)
	}
	return open(path)
}

func open(path string) (*os.File, error) {
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = notRegular(path)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func notRegular(path string) error {
	return &fs.PathError{Op: "open", Path: path, Err: ErrNotRegular}
}
