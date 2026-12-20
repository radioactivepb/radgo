package epub

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

// TestMaxItemSizeNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxItemSize means 256 MiB, and a negative value means
// no limit.
func TestMaxItemSizeNegativeUnlimited(t *testing.T) {
	for _, tc := range []struct{ in, want int64 }{{0, 256 << 20}, {-1, math.MaxInt64 - 1}, {9, 9}} {
		if got := maxItemSize(&Options{MaxItemSize: tc.in}); got != tc.want {
			t.Errorf("MaxItemSize %d: limit %d, want %d", tc.in, got, tc.want)
		}
	}
}

// TestMaxItemSizeMaxInt64 is issue #165 (Addendum 20, V3): MaxItemSize
// math.MaxInt64 made the read limit MaxItemSize+1 wrap negative, so every
// item read as empty. It now means no limit, as a negative value does.
func TestMaxItemSizeMaxInt64(t *testing.T) {
	if got := maxItemSize(&Options{MaxItemSize: math.MaxInt64}); got != math.MaxInt64-1 {
		t.Errorf("limit %d, want %d", got, int64(math.MaxInt64-1))
	}
	data := sampleBook(t)
	b, err := Open(bytes.NewReader(data), int64(len(data)), &Options{MaxItemSize: math.MaxInt64})
	if err != nil {
		t.Fatal(err)
	}
	if s, err := b.Text(); err != nil || !strings.Contains(s, "First chapter text") {
		t.Errorf("MaxItemSize MaxInt64: %q %v", s, err)
	}
}
