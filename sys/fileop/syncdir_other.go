//go:build !windows

package fileop

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

// syncDir flushes the folder dir's entries to disk. File systems that
// cannot sync a folder (EINVAL, unsupported) are not an error, nor is a
// folder the caller may write to but not read (a drop box), which cannot
// be opened for syncing.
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
