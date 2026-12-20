//go:build darwin

package ffi_test

import (
	"fmt"
	"log"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
)

// Look up a symbol without panicking when it may be missing.
func ExampleLibrary_Sym() {
	libc, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		log.Print(err)
		return
	}
	fn, err := libc.Sym("getpid")
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println("pid:", ffi.Call(fn))
}

// Read a C string returned by a function.
func ExampleGoString() {
	libc, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		log.Print(err)
		return
	}
	name := ffi.CString("HOME")
	p := ffi.Call(libc.MustSym("getenv"), uintptr(unsafe.Pointer(&name[0])))
	if p != 0 {
		fmt.Println(ffi.GoString(p))
	}
}
