//go:build unix

package a11y

import (
	"syscall"
	"unsafe"
)

// mapChunk maps size bytes of zeroed memory outside the Go heap for COM
// object blocks, or returns 0. Chunks are never unmapped: freed blocks
// are reused.
func mapChunk(size int) uintptr {
	b, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_ANON|syscall.MAP_PRIVATE)
	if err != nil {
		return 0
	}
	return uintptr(unsafe.Pointer(&b[0]))
}
