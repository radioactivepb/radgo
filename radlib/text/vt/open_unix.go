//go:build unix

package vt

import (
	"os"
	"syscall"
)

// fileMedium says that images can be sent as files or shared memory here.
const fileMedium = true

// ownFile reports whether the file belongs to the user.
func ownFile(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

// openMedium opens a file named in a kitty graphics command.
// O_NONBLOCK: opening a FIFO nobody writes to would otherwise hang.
// O_NOFOLLOW: the path must still be what was just checked.
func openMedium(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_NOCTTY, 0)
}
