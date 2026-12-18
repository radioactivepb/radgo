//go:build unix

package fontconfig

import (
	"io/fs"
	"os"
	"syscall"
)

// openFile opens a configuration file or directory without blocking: a
// FIFO swapped in after the Stat opens at once (and is then refused by
// its mode) instead of waiting for a writer.
func openFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// fileID identifies a file on this machine.
type fileID struct{ dev, ino uint64 }

// idOf returns fi's identity, when fi is from the operating system.
func idOf(fi fs.FileInfo) (fileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return fileID{}, false
	}
	return fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}
