//go:build !windows

package fileop

import (
	"errors"
	"os"
	"syscall"
)

// syncDir flushes the folder dir's entries to disk. File systems that
// cannot sync a folder (EINVAL, unsupported) are not an error.
func syncDir(dir string) error {
	f, err := os.Open(dir)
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
