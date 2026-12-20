//go:build (linux && (amd64 || arm64 || 386)) || darwin

package ffi

import (
	"testing"
	"unsafe"
)

// GoString and Deref take addresses of Go memory too; under -race
// checkptr used to abort on them (issue #66).
func TestGoStringGoMemory(t *testing.T) {
	stack := [8]byte{'h', 'i', 0}
	if got := GoString(uintptr(unsafe.Pointer(&stack[0]))); got != "hi" {
		t.Fatalf("stack buffer: %q", got)
	}
	heap := CString("hello")
	if got := GoString(uintptr(unsafe.Pointer(&heap[0]))); got != "hello" {
		t.Fatalf("heap buffer: %q", got)
	}
	v := uintptr(0x1234)
	if got := Deref(uintptr(unsafe.Pointer(&v))); got != 0x1234 {
		t.Fatalf("Deref = %#x", got)
	}
	if GoString(0) != "" {
		t.Fatal("GoString(0)")
	}
}
