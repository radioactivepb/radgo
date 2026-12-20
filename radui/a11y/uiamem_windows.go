package a11y

import "syscall"

// mapChunk maps size bytes of zeroed memory outside the Go heap for COM
// object blocks, or returns 0. It uses an anonymous file mapping (backed
// by the paging file), which package syscall offers without loading
// another DLL. Chunks are never unmapped: freed blocks are reused.
func mapChunk(size int) uintptr {
	h, err := syscall.CreateFileMapping(syscall.InvalidHandle, nil, syscall.PAGE_READWRITE, 0, uint32(size), nil)
	if err != nil {
		return 0
	}
	defer syscall.CloseHandle(h) // the view keeps the section alive
	p, err := syscall.MapViewOfFile(h, syscall.FILE_MAP_WRITE, 0, 0, uintptr(size))
	if err != nil {
		return 0
	}
	return p
}
