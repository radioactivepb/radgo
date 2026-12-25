//go:build unix

package instance

import (
	"errors"
	"os"
	"syscall"
)

var errLocked = errors.New("locked")

func tryLock(f *os.File) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errLocked
	}
	return err
}

// lockFlags are added when the lock file is opened: it is never a link.
const lockFlags = syscall.O_NOFOLLOW

// ownDir reports whether dir is a directory that belongs to this user and
// that nobody else can write to.
func ownDir(dir string) bool {
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() || fi.Mode().Perm()&0o022 != 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Geteuid()
}

// connectionLost reports whether err says that the other end closed the
// connection.
func connectionLost(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNABORTED)
}

// allowRaise does nothing: Wayland and X11 pass a token instead
// (Message.ActivationToken), and macOS lets a program raise itself.
func allowRaise(string) {}

// shortName is for Windows.
func shortName(dir string) string { return dir }
