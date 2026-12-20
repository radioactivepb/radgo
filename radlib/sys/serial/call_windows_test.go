//go:build windows

package serial

import (
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// TestCallPointerSurvivesStackGrowth checks that call keeps a structure on
// the caller's stack valid for the system call, as configure, setTimeout
// and status rely on: the uintptr conversion happens before call runs,
// and the stack can grow inside it (p.Find, the variadic LazyProc.Call).
// RtlFillMemory returns nothing, so call's error is ignored.
func TestCallPointerSurvivesStackGrowth(t *testing.T) {
	fill := syscall.NewLazyDLL("kernel32.dll").NewProc("RtlFillMemory")
	if err := fill.Find(); err != nil {
		t.Skip(err)
	}
	for depth := 0; depth < 300; depth++ {
		got := make(chan string)
		go func() {
			var buf [32]byte
			atDepth(depth, func() {
				_ = call(fill, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 'x')
			})
			got <- string(buf[:])
		}()
		if s := <-got; s != strings.Repeat("x", 32) {
			t.Fatalf("depth %d: RtlFillMemory through call wrote %q", depth, s)
		}
	}
}

//go:noinline
func atDepth(n int, f func()) {
	var pad [48]byte
	if n == 0 {
		f()
		return
	}
	atDepth(n-1, f)
	pad[n%len(pad)]++
}
