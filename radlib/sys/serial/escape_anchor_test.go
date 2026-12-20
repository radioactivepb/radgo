package serial

import (
	"os"
	"strings"
	"testing"
)

// The Windows backend keeps the Read and Write buffers in sysPort fields
// only to make them escape to the heap (see the comment on rbuf in
// serial_windows.go and commit 21b911f): overlapped I/O uses the buffer
// after ReadFile and WriteFile return, and a stack buffer could move
// under the driver. Nothing reads the fields, so a cleanup could delete
// them without any other test noticing. This test reads the source, so it
// runs on every platform, Windows included, and fails if the stores go.
func TestEscapeAnchors(t *testing.T) {
	src, err := os.ReadFile("serial_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, anchor := range []string{
		"rbuf, wbuf []byte",
		"s.rbuf = b\n",
		"s.wbuf = b\n",
		"runtime.KeepAlive(b)",
		"runtime.KeepAlive(chunk)",
		"//go:uintptrescapes\nfunc call(",
	} {
		if !strings.Contains(string(src), anchor) {
			t.Errorf("serial_windows.go lost %q: overlapped buffers or call arguments may stay on the stack (see 21b911f)", anchor)
		}
	}
}
