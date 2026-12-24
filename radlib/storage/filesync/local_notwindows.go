//go:build !windows

package filesync

import (
	"context"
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

const errTooManyOpen = syscall.EMFILE

func isTooManyOpen(err error) bool {
	return errors.Is(err, errTooManyOpen) || errors.Is(err, syscall.ENFILE)
}

// isHeld reports whether a file could not be looked at for a reason that may
// pass, not for its name.
func isHeld(err error) bool { return errors.Is(err, fs.ErrPermission) }

// isBusy reports whether a file could not be opened or flushed because
// somebody has it open.
func isBusy(error, bool) bool { return false }

func isCrossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }

// lstatIn is r.Lstat.
func lstatIn(r *os.Root, name string) (fs.FileInfo, error) { return r.Lstat(name) }

func (l *local) warm(context.Context, []string) {}

// mayNotWrite reports whether an error says that we have no right to write
// there, or that nobody can.
func mayNotWrite(err error) bool {
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS)
}

func isNotEmpty(err error) bool {
	return errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST)
}

// syncRead syncs a file that is open for reading. A file system that cannot
// do that is not an error.
func syncRead(f *os.File) error {
	err := f.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) || mayNotWrite(err) {
		return nil
	}
	return err
}

// openForSync opens a folder for its flush, or returns nil if that has no use.
func openForSync(d *folder) (*os.File, error) { return d.root.Open(".") }

// needNotSync reports whether an error that keeps a folder from being
// opened for syncDirs is none: if we have no right to.
func (l *local) needNotSync(_ string, err error) bool { return errors.Is(err, fs.ErrPermission) }

// syncFolder makes the names in a folder durable. A file system that cannot
// do that is not an error.
func syncFolder(f *os.File) error {
	err := f.Sync()
	if errors.Is(err, syscall.EINVAL) || errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	return err
}
