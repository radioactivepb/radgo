//go:build linux

package wayland

import (
	"fmt"
	"syscall"
	"unsafe"
)

const (
	mfdCloexec      = 0x1
	mfdAllowSealing = 0x2
)

// ShmFile is an anonymous memory file mapped into this process, suitable
// for wl_shm pools.
type ShmFile struct {
	FD   int
	Data []byte
}

// NewShmFile creates an anonymous file of the given size with
// memfd_create and maps it read-write.
func NewShmFile(size int) (*ShmFile, error) {
	name := []byte("wayland-shm\x00")
	fd, _, errno := syscall.Syscall(sysMemfdCreate, uintptr(unsafe.Pointer(&name[0])), mfdCloexec|mfdAllowSealing, 0)
	if errno != 0 {
		return nil, fmt.Errorf("wayland: memfd_create: %w", errno)
	}
	f := &ShmFile{FD: int(fd)}
	if err := f.Resize(size); err != nil {
		syscall.Close(f.FD)
		return nil, err
	}
	return f, nil
}

// Resize changes the file size and remaps it. Previous slices of Data
// become invalid.
func (f *ShmFile) Resize(size int) error {
	if f.Data != nil {
		if err := syscall.Munmap(f.Data); err != nil {
			return err
		}
		f.Data = nil
	}
	if err := syscall.Ftruncate(f.FD, int64(size)); err != nil {
		return fmt.Errorf("wayland: ftruncate: %w", err)
	}
	b, err := syscall.Mmap(f.FD, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return fmt.Errorf("wayland: mmap: %w", err)
	}
	f.Data = b
	return nil
}

// Close unmaps and closes the file.
func (f *ShmFile) Close() error {
	if f.Data != nil {
		syscall.Munmap(f.Data)
		f.Data = nil
	}
	return syscall.Close(f.FD)
}
