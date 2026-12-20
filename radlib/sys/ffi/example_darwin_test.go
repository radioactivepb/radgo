package ffi_test

import (
	"fmt"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// Call a C function in a system library without cgo.
func Example() {
	libc, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		panic(err)
	}
	strlen := libc.MustSym("strlen")
	s := ffi.CString("hello") // NUL-terminated; keep it alive during the call
	n := ffi.Call(strlen, uintptr(unsafe.Pointer(&s[0])))
	fmt.Println(n) // 5
}
