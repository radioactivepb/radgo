//go:build unix || windows

package fswatch

import (
	"errors"
	"syscall"
)

// Windows error codes, kept here so that winTransient is tested on every
// system.
const (
	winErrorAccessDenied     syscall.Errno = 5
	winErrorSharingViolation syscall.Errno = 32
)

// winTransient reports whether err is one of the Windows errors that
// opening a directory gives for a moment after a rename or during a
// delete.
func winTransient(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e) && (e == winErrorSharingViolation || e == winErrorAccessDenied)
}
