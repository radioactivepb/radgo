//go:build !windows

package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// replace renames from over to; rename(2) replaces atomically.
func replace(from, to string) error { return os.Rename(from, to) }

// syncDir flushes the folder dir's entries to disk, so the rename
// survives a power cut. File systems that cannot sync a folder (EINVAL,
// unsupported) are not an error, nor is a folder the caller may write to
// but not read, which cannot be opened for syncing.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err != nil {
		return err
	}
	err = f.Sync()
	f.Close()
	if err != nil && (errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported)) {
		return nil
	}
	return err
}
