//go:build linux && (amd64 || arm64 || (386 && dynlink386))

package dynlink_test

import (
	"fmt"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
	_ "git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink" // gives sys/ffi a loader
)

// Load libc and call strlen. Pointers go in with Frame.Ptr (or written as
// uintptr(unsafe.Pointer(p)) directly in an ffi.Call argument), which keeps
// what they point to alive and on the heap for the call.
func Example() {
	libc, err := ffi.Open("libc.so.6", ffi.RTLD_NOW)
	if err != nil {
		fmt.Println(err)
		return
	}
	s := ffi.CString("hello")
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&s[0]))
	if err := f.Call(libc.MustSym("strlen")); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(f.R0)
	// Output: 5
}
