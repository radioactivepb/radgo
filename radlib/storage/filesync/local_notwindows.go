//go:build !windows

package filesync

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

func createPerm(perm fs.FileMode) fs.FileMode { return perm }

func checkName(string) error { return nil }

func isFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

func isCrossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }

func isNotEmpty(err error) bool {
	return errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST)
}

// syncRead syncs a file that is open for reading. A file system that cannot
// do that is not an error.
func syncRead(f *os.File) error {
	err := f.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) || errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
		return nil
	}
	return err
}

// syncFolder makes the names in a folder durable. A file system that cannot
// do that, or a folder that may not be opened, is not an error.
func syncFolder(r *os.Root) error {
	f, err := r.Open(".")
	if errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	err = f.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	return err
}
