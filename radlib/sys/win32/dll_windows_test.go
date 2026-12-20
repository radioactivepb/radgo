//go:build windows

package win32

import (
	"strings"
	"testing"
	"unsafe"
)

// TestCallPointerSurvivesStackGrowth passes a goroutine-stack buffer as
// uintptr(unsafe.Pointer(...)) the way the wrappers do. The conversion is
// made before Call runs, and the stack can grow inside Call (its prologue,
// Find's first lookup); without //go:uintptrescapes the buffer stays on
// the stack and RtlFillMemory writes to the old copy. Calling at many
// depths, with a fresh Proc so Find does real work, makes the growth land
// inside Call for some of them.
func TestCallPointerSurvivesStackGrowth(t *testing.T) {
	if err := kernel32.Proc("RtlFillMemory").Find(); err != nil {
		t.Skip(err)
	}
	for depth := 0; depth < 300; depth++ {
		got := make(chan string)
		go func() {
			var buf [32]byte
			atDepth(depth, func() {
				kernel32.Proc("RtlFillMemory").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 'x')
			})
			got <- string(buf[:])
		}()
		if s := <-got; s != strings.Repeat("x", 32) {
			t.Fatalf("depth %d: RtlFillMemory through Call wrote %q", depth, s)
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
