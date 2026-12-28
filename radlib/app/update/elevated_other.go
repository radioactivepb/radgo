//go:build !windows

package update

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"git.radon.win/radon/radgo/radlib/sys/flock"
)

func openSelf() (*os.File, string, error) {
	name, err := resolvedSelf()
	if err != nil {
		return nil, "", err
	}
	open := name
	if runtime.GOOS == "linux" {
		open = "/proc/self/exe" // the running file, whatever is at its path now
	}
	f, err := os.Open(open)
	return f, name, err
}

// stage makes the new program's file beside target. Only its owner, the
// administrator, can use it.
func stage(target string) (*os.File, error) {
	return os.OpenFile(tempName(target, helperNewTag), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
}

// unstage removes what stage made. The file may have been moved.
func unstage(name string) { os.Remove(name) }

// removeStaged removes what the stage of a helper that was killed left.
func removeStaged(name string) error { return os.Remove(name) }

// openToOthers gives the new program the old one's group and mode. The
// owner stays the administrator, whom the location check wants there.
func openToOthers(f *os.File, old fs.FileInfo) error {
	if gid, ok := groupOf(old); ok {
		if err := f.Chown(-1, gid); err != nil {
			return err
		}
	}
	return f.Chmod(old.Mode().Perm())
}

func accessList(string) ([]byte, error) { return nil, nil }

func publish(string, []byte) error { return nil }

func removeOld(name string) { os.Remove(name) }

var errLocked = errors.New("locked")

// lockTarget keeps a second helper out until unlock, with a file beside the
// program that only the administrator can open: a lock on the program
// itself could be held by any user, for good.
func lockTarget(name string) (unlock func(), err error) {
	p := filepath.Join(filepath.Dir(name), "."+filepath.Base(name)+".update-lock")
	f, err := os.OpenFile(p, os.O_RDWR|os.O_CREATE|noFollow, 0o600)
	if err != nil {
		return nil, err
	}
	if err := flock.TryLock(f, flock.Exclusive); err != nil {
		f.Close()
		return nil, err
	}
	// The holder removes the file before it lets go, so this may be the
	// lock on one that is gone while another helper has the next.
	a, err := f.Stat()
	if err == nil {
		var b fs.FileInfo
		if b, err = os.Lstat(p); err == nil && !os.SameFile(a, b) {
			err = errLocked
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		os.Remove(p)
		f.Close()
	}, nil
}
