//go:build windows && (amd64 || arm64)

package main

import (
	"testing"
	"unsafe"
)

func TestSizes(t *testing.T) {
	if a, b := unsafe.Sizeof(wndClassEx{}), unsafe.Sizeof(message{}); a != 80 || b != 48 {
		t.Error(a, b)
	}
}
