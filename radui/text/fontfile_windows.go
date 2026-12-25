package text

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// systemFile reports whether the file at path is in the Fonts folder of
// Windows. A file that is mapped can't be cut short, but not deleted either,
// so the fonts that are installed for one user only are left alone.
func systemFile(path string) bool {
	root := os.Getenv("SystemRoot")
	return root != "" && strings.EqualFold(filepath.Dir(path), filepath.Join(root, "Fonts"))
}

func mapOpen(f *os.File, size int) ([]byte, error) {
	h, err := syscall.CreateFileMapping(syscall.Handle(f.Fd()), nil, syscall.PAGE_READONLY, 0, 0, nil)
	if err != nil {
		return nil, os.NewSyscallError("CreateFileMapping", err)
	}
	defer syscall.CloseHandle(h) // the view keeps the mapping
	p, err := syscall.MapViewOfFile(h, syscall.FILE_MAP_READ, 0, 0, uintptr(size))
	if err != nil {
		return nil, os.NewSyscallError("MapViewOfFile", err)
	}
	return unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), size), nil
}
