//go:build unix

package screenshot

import (
	"os"
	"syscall"
)

// openNoBlock opens path for reading without blocking on a FIFO with no
// writer; the caller then refuses anything but a regular file.
func openNoBlock(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
