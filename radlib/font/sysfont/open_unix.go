//go:build unix

package sysfont

import (
	"os"
	"syscall"
)

// openFont opens a font file for reading without blocking: a FIFO put in
// place of a font after Scan looked at it opens at once (and is then
// refused by its mode) instead of waiting for a writer. O_NONBLOCK does
// not change reads of regular files.
func openFont(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
