package download

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/net/retry"
)

// errForeign is wrapped by the error for a file that another user put
// into a shared folder.
var errForeign = fmt.Errorf("file of another user in a shared folder: %w", fs.ErrPermission)

// errLinked is wrapped by the error for a ".part" file that is a hard
// link: writing to it would change the file under its other names.
var errLinked = errors.New("file has other names (hard links)")

// foreignIn is the rule for files in a shared folder, one with the sticky
// bit that others may write to, such as /tmp: only what the process's own
// user, the folder's owner or root put there is used. It is the rule of
// Linux's fs.protected_symlinks and fs.protected_regular settings, which do
// not cover a link that a program reads and resolves itself, and which
// other systems do not have. In a folder without the sticky bit, whoever
// may write to it can replace every file in it anyway.
func foreignIn(folder fs.FileMode, folderUID, uid, euid int) bool {
	return folder&fs.ModeSticky != 0 && folder&0o022 != 0 &&
		uid != euid && uid != folderUID && uid != 0
}

// inShared reports whether name is in a folder where foreignIn can hold.
func inShared(name string) bool {
	di, err := os.Stat(filepath.Dir(name))
	return err == nil && di.Mode()&fs.ModeSticky != 0 && di.Mode()&0o022 != 0
}

// foreign reports whether fi, a file in dir, is another user's in the
// sense of foreignIn. It is false where files have no numeric owner.
func foreign(dir string, fi fs.FileInfo) bool {
	di, err := os.Stat(dir)
	if err != nil {
		return false
	}
	folderUID, _, ok1 := ownerAndLinks(di)
	uid, _, ok2 := ownerAndLinks(fi)
	return ok1 && ok2 && foreignIn(di.Mode(), folderUID, uid, os.Geteuid())
}

// checkTarget refuses a file or link at name that is foreign. A link is
// judged by its own owner, not by what it points at.
func checkTarget(name string) error {
	if fi, err := os.Lstat(name); err == nil && foreign(filepath.Dir(name), fi) {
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
