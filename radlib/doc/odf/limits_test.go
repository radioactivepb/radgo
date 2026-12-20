package odf

import (
	"math"
	"testing"
)

// TestMaxPartSizeNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxPartSize means 256 MiB, and a negative value means
// no limit.
func TestMaxPartSizeNegativeUnlimited(t *testing.T) {
	for _, tc := range []struct{ in, want int64 }{{0, 256 << 20}, {-1, math.MaxInt64 - 1}, {9, 9}} {
		if got := maxPartSize(&Options{MaxPartSize: tc.in}); got != tc.want {
			t.Errorf("MaxPartSize %d: limit %d, want %d", tc.in, got, tc.want)
		}
	}
}

// TestMaxPartSizeMaxInt64 is issue #165 (Addendum 20, V3): MaxPartSize
// math.MaxInt64 made the read limit MaxPartSize+1 wrap negative, so every
// part read as empty. It now means no limit, as a negative value does.
func TestMaxPartSizeMaxInt64(t *testing.T) {
	if got := maxPartSize(&Options{MaxPartSize: math.MaxInt64}); got != math.MaxInt64-1 {
		t.Errorf("limit %d, want %d", got, int64(math.MaxInt64-1))
	}
	want, err := ReadTextFile("testdata/sample.odt", nil)
	if err != nil {
		t.Fatal(err)
	}
	d, err := ReadTextFile("testdata/sample.odt", &Options{MaxPartSize: math.MaxInt64})
	if err != nil || d.Text() != want.Text() {
		t.Errorf("MaxPartSize MaxInt64: %v", err)
	}
}
