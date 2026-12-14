package fileop

import (
	"errors"
	"syscall"
)

// errorNotSameDevice is ERROR_NOT_SAME_DEVICE, which MoveFileEx returns
// for a rename across volumes.
const errorNotSameDevice syscall.Errno = 17

func crossDevice(err error) bool {
	return errors.Is(err, errorNotSameDevice) || errors.Is(err, syscall.EXDEV)
}
