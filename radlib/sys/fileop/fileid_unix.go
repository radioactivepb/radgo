//go:build unix

package fileop

import (
	"io/fs"
	"syscall"
)

// fileID tells two items apart without a path: the device and the number
// of the file on it.
func fileID(fi fs.FileInfo) (id [2]uint64, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return id, false
	}
	return [2]uint64{uint64(st.Dev), uint64(st.Ino)}, true
}
