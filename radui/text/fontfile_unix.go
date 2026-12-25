//go:build darwin || linux

package text

import (
	"errors"
	"os"
	"syscall"
)

// systemFile reports whether the file at path belongs to the system: the
// user can't write to it. The system's updates put a new file in its place.
func systemFile(path string) bool {
	const write = 2
	err := syscall.Access(path, write)
	return errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS)
}

func mapOpen(f *os.File, size int) ([]byte, error) {
	b, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ, syscall.MAP_PRIVATE)
	return b, os.NewSyscallError("mmap", err)
}
