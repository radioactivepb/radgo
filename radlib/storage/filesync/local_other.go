//go:build !linux && !darwin && !windows

package filesync

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

func link(d *folder, a string, e *folder, b string) error {
	return os.Link(filepath.Join(d.path, a), filepath.Join(e.path, b))
}

func rename(d *folder, a string, e *folder, b string) error {
	return os.Rename(filepath.Join(d.path, a), filepath.Join(e.path, b))
}

func unlink(d *folder, name string) error {
	fi, err := d.root.Lstat(name)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return ErrChanged
	}
	return d.root.Remove(name)
}

func removeDir(d *folder, name string) error {
	fi, err := d.root.Lstat(name)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return ErrChanged
	}
	return d.root.Remove(name)
}

func moveNoReplace(d *folder, a string, e *folder, b string) error { return moveChecked(d, a, e, b) }

func exchange(d *folder, a string, e *folder, b string) error { return errors.ErrUnsupported }

func changeTime(fs.FileInfo) int64 { return 0 }

func fileNumber(fs.FileInfo) (dev, ino uint64) { return 0, 0 }

func stableNumbers(*os.File) bool { return false }

func setModTime(*os.File, time.Time) error { return errors.ErrUnsupported }

func flushAll(list []flushFile) []error { return flushEach(list) }
