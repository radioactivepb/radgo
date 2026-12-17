//go:build linux && (amd64 || arm64)

package dynlink_test

import (
	"fmt"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
	_ "git.radon.win/radon/radlib-go/v2/sys/ffi/dynlink" // gives sys/ffi a loader
)

// Sort with libc's qsort and a comparator written in Go. The comparator
// runs on a goroutine while qsort's thread waits for its answer.
func Example_callback() {
	libc, err := ffi.Open("libc.so.6", ffi.RTLD_NOW)
	if err != nil {
		fmt.Println(err)
		return
	}
	// int cmp(const void *a, const void *b)
	cmp, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		x := *(*int32)(a.Ptr(0))
		y := *(*int32)(a.Ptr(1))
		a.R0 = uintptr(int64(x - y)) // int result: low 32 bits
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer cmp.Free()

	v := []int32{5, 3, 9, 1, 7}
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&v[0])).Int(uintptr(len(v))).Int(4).Int(cmp.Addr())
	if err := f.Call(libc.MustSym("qsort")); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(v, cmp.Err())
	// Output: [1 3 5 7 9] <nil>
}
