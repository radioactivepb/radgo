package download

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/internal/sharedir"
	"git.radon.win/radon/radgo/radlib/net/retry"
)

// errForeign is wrapped by the error for a file that another user put
// into a shared folder.
var errForeign = fmt.Errorf("file of another user in a shared folder: %w", fs.ErrPermission)

// errLinked is wrapped by the error for a ".part" file that is a hard
// link: writing to it would change the file under its other names.
var errLinked = errors.New("file has other names (hard links)")

// checkTarget refuses a file or link at name that is another user's
// in a shared folder; see internal/sharedir for the rule.
func checkTarget(name string) error {
	if fi, err := os.Lstat(name); err == nil && sharedir.Foreign(filepath.Dir(name), fi) {
		return retry.Permanent(fmt.Errorf("download: %s: %w", name, errForeign))
	}
	return nil
}

// claim creates an empty file at name, which must be free, so that
// nothing else can appear there before the finished file is renamed over
// it. The error matches fs.ErrExist when name is taken, also by a link.
func claim(name string) (fs.FileInfo, error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		if _, lerr := os.Lstat(name); lerr == nil && !errors.Is(err, fs.ErrExist) {
			err = fmt.Errorf("%w: %w", fs.ErrExist, err) // Windows says "access denied" for a folder
		}
		return nil, err
	}
	fi, err := f.Stat()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		return nil, err
	}
	return fi, nil
}

// unclaim removes the file that claim made, unless another took its place.
func unclaim(name string, claimed fs.FileInfo) {
	if fi, err := os.Lstat(name); err == nil && os.SameFile(fi, claimed) {
		os.Remove(name)
	}
}
