//go:build !unix

package vt

import (
	"errors"
	"os"
)

// fileMedium says that readMedium refuses before it looks at the path.
const fileMedium = false

// ownFile is not needed where readMedium refuses.
func ownFile(os.FileInfo) bool { return false }

// openMedium refuses: file and shared memory transmission of kitty
// graphics is only supported on Unix, where the path checks were written.
func openMedium(string) (*os.File, error) {
	return nil, errors.New("file transmission is not supported on this system")
}
