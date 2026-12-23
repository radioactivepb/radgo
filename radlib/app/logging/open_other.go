//go:build !windows

package logging

import (
	"io/fs"
	"os"
)

// openAppend opens path for appending, creating it if create is set
// (failing with fs.ErrExist if it exists).
func openAppend(path string, create bool, perm fs.FileMode) (*os.File, error) {
	if create {
		return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, perm)
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
}
