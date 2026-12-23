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
