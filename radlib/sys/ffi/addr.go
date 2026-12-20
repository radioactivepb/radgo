//go:build (linux && (amd64 || arm64 || 386)) || darwin

package ffi

import "unsafe"

// addr turns an address from C (or one the caller took from a Go value
// with uintptr(unsafe.Pointer(...))) back into a pointer.
//
// It reads the pointer from memory rather than converting uintptr to
// unsafe.Pointer or adding to a nil pointer: checkptr (on under -race
// and -d=checkptr) treats both of those as arithmetic with no valid
// base and aborts when the address lies in a Go allocation, such as a
// []byte buffer passed to snprintf (issue #66). Arithmetic on the
// returned pointer, as GoString does with unsafe.Add, is still checked
// against the allocation it points into.
//
// The caller must keep any Go memory at p alive while it is used.
func addr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}
