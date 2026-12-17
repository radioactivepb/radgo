//go:build unix

package fontconfig

import (
	"os"
	"syscall"
)

// openFile opens a configuration file or directory without blocking: a
// FIFO swapped in after the Stat opens at once (and is then refused by
// its mode) instead of waiting for a writer.
func openFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
