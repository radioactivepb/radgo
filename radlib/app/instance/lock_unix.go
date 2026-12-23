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

// allowRaise does nothing: Wayland and X11 pass a token instead
// (Message.ActivationToken), and macOS lets a program raise itself.
func allowRaise(string) {}

// shortName is for Windows.
func shortName(dir string) string { return dir }
