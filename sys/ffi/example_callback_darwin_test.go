package ffi_test

import (
	"fmt"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/ffi"
)

// Sort with libSystem's qsort and a comparator written in Go. The
// comparator runs on a goroutine while qsort's thread waits for it.
func ExampleNewCallback() {
	libc, err := ffi.Open("/usr/lib/libSystem.B.dylib", ffi.RTLD_LAZY)
	if err != nil {
		panic(err)
	}
	// int cmp(const void *a, const void *b)
	cmp, err := ffi.NewCallback(func(a *ffi.CallbackArgs) {
		x, y := *(*int32)(a.Ptr(0)), *(*int32)(a.Ptr(1))
		a.R0 = uintptr(int64(x - y)) // int result: low 32 bits
	})
	if err != nil {
		panic(err)
	}
	defer cmp.Free()

	v := []int32{5, 3, 9, 1, 7}
	var f ffi.Frame
	f.Ptr(unsafe.Pointer(&v[0])).Int(uintptr(len(v))).Int(4).Int(cmp.Addr())
	if err := f.Call(libc.MustSym("qsort")); err != nil {
		panic(err)
	}
	fmt.Println(v, cmp.Err())
	// Output: [1 3 5 7 9] <nil>
}
