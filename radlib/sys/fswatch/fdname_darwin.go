//go:build darwin

package fswatch

import (
	"bytes"
	"syscall"
	"unsafe"
)

const (
	fGetPath   = 50   // F_GETPATH
	maxPathLen = 1024 // MAXPATHLEN, which F_GETPATH needs
)

// nameExists reports whether the path the system has for the open file fd
// still names that file. It is false for a file that has been removed:
// the lookup fails, or gives its last path, where there is nothing or
// another file by now. When in doubt (a path that may not be looked up)
// it is true.
func nameExists(fd uintptr) bool {
	var buf [maxPathLen]byte
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, fd, fGetPath, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return e != syscall.ENOENT
	}
	n := bytes.IndexByte(buf[:], 0)
	if n <= 0 {
		return true
	}
	var open, named syscall.Stat_t
	if syscall.Fstat(int(fd), &open) != nil {
		return true
	}
	for {
		switch err := syscall.Lstat(string(buf[:n]), &named); err {
		case nil:
			return named.Dev == open.Dev && named.Ino == open.Ino
		case syscall.EINTR:
		case syscall.ENOENT, syscall.ENOTDIR:
			return false
		default:
			return true
		}
	}
}
