//go:build !unix && !windows

package instance

import (
	"errors"
	"os"
)

var errLocked = errors.New("locked")

func tryLock(*os.File) error { return errors.ErrUnsupported }

func connectionLost(error) bool { return false }

func allowRaise(string) {}

// shortName is for Windows.
func shortName(dir string) string { return dir }
