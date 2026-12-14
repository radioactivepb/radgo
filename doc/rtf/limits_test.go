package rtf

import (
	"math"
	"strings"
	"testing"
)

// TestMaxSizeNegativeUnlimited is issue #108 (DECISIONS.md, 2026-12-09):
// zero MaxSize means 256 MiB, and a negative value means no limit.
func TestMaxSizeNegativeUnlimited(t *testing.T) {
	for _, tc := range []struct{ in, want int64 }{{0, 256 << 20}, {-1, math.MaxInt64 - 1}, {9, 9}} {
		if got := maxSize(&Options{MaxSize: tc.in}); got != tc.want {
			t.Errorf("MaxSize %d: limit %d, want %d", tc.in, got, tc.want)
		}
	}
	d, err := Read(strings.NewReader(`{\rtf1 hello}`), &Options{MaxSize: -1})
	if err != nil || !strings.Contains(d.Text(), "hello") {
		t.Errorf("MaxSize -1: %v", err)
	}
}

// TestMaxSizeMaxInt64 is issue #165 (Addendum 20, V3): MaxSize
// math.MaxInt64 made the read limit MaxSize+1 wrap negative, so Read read
// nothing. It now means no limit, as a negative value does.
func TestMaxSizeMaxInt64(t *testing.T) {
	if got := maxSize(&Options{MaxSize: math.MaxInt64}); got != math.MaxInt64-1 {
		t.Errorf("limit %d, want %d", got, int64(math.MaxInt64-1))
	}
	d, err := Read(strings.NewReader(`{\rtf1 hello}`), &Options{MaxSize: math.MaxInt64})
	if err != nil || !strings.Contains(d.Text(), "hello") {
		t.Errorf("MaxSize MaxInt64: %v", err)
	}
}
