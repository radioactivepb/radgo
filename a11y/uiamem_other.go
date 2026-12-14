//go:build !unix && !windows

package a11y

import "unsafe"

// chunks keeps every chunk reachable forever. These platforms never run
// the Windows provider; the core is only built (and tested) here, and
// the Go collector does not move objects.
var chunks [][]uintptr

func mapChunk(size int) uintptr {
	c := make([]uintptr, uintptr(size)/ptrSize)
	liveMu.Lock()
	chunks = append(chunks, c)
	liveMu.Unlock()
	return uintptr(unsafe.Pointer(&c[0]))
}
