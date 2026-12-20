package lzma

import (
	"math"
	"testing"
)

// Issue #431: window.valid narrowed the distance to int, which is
// negative on 32-bit platforms for 2^31 or more, so such a distance
// passed as inside any dictionary once more than 2 GiB had been written,
// and getByte and copyMatch then indexed outside the buffer. Run with
// GOARCH=386 to see the old failure; the result is the same everywhere.
func TestIssue431WindowValidLargeDistance(t *testing.T) {
	w := window{buf: make([]byte, 4096), size: 4096, pos: 10, full: true, total: 3 << 30}
	for _, dist := range []uint32{1 << 31, 1<<31 + 1, 3 << 30, math.MaxUint32, 4096, 1 << 20} {
		if w.valid(dist) {
			t.Errorf("valid(%#x) is true with a 4096-byte dictionary and %d bytes written", dist, w.total)
		}
	}
	for _, dist := range []uint32{0, 9, 10, 4095} {
		if !w.valid(dist) {
			t.Errorf("valid(%d) is false", dist)
		}
		_ = w.getByte(dist) // in range
	}
	// Before the dictionary is full, the bytes written are the limit.
	w = window{buf: make([]byte, 4096), size: 1 << 20, pos: 10, total: 10}
	if !w.valid(9) || w.valid(10) || w.valid(1<<31) {
		t.Errorf("valid with 10 bytes written: %v %v %v", w.valid(9), w.valid(10), w.valid(1<<31))
	}
}
