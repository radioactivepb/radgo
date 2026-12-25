//go:build darwin || linux

package text

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// systemFile reports whether the file at path came with the system, whose
// updates put a new file in the place of an old one. That goes by where the
// file is: one that the user can't write to may still be cut short, as the
// user's fonts seen from inside a Flatpak.
func systemFile(path string) bool {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, dir := range systemDirs {
		if strings.HasPrefix(path, dir) {
			return true
		}
	}
	return false
}

func mapOpen(f *os.File, size int) ([]byte, error) {
	b, err := syscall.Mmap(int(f.Fd()), 0, size, syscall.PROT_READ, syscall.MAP_PRIVATE)
	return b, os.NewSyscallError("mmap", err)
}
