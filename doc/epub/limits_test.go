package epub

import (
	"math"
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
