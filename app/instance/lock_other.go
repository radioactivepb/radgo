//go:build !unix

package instance

import (
	"errors"
	"os"
)

var errLocked = errors.New("locked")

func tryLock(*os.File) error { return errors.ErrUnsupported }
