//go:build darwin

package fswatch

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"syscall"
	"unsafe"
)

const (
	fGetPath   = 50   // F_GETPATH
	maxPathLen = 1024 // MAXPATHLEN, which F_GETPATH needs
)

// nameExists reports whether the path the system has for the open file fd
// names something. It is false for a file that has been removed: the
// lookup fails, or gives its last path. When in doubt (a path that may
// not be looked up) it is true.
func nameExists(fd uintptr) bool {
	var buf [maxPathLen]byte
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, fd, fGetPath, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return e != syscall.ENOENT
	}
	n := bytes.IndexByte(buf[:], 0)
	if n <= 0 {
		return true
	}
	_, err := os.Lstat(string(buf[:n]))
	return !errors.Is(err, fs.ErrNotExist)
}
