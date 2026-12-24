package window

import (
	"math"
	"testing"
	"time"
)

func TestMsClock(t *testing.T) {
	var c msClock
	if got := c.at(0); got != 0 {
		t.Errorf("a stamp of 0: %v", got)
	}
	first := c.at(math.MaxUint32 - 9)
	for _, s := range []struct {
		ms   uint32
		want time.Duration // since first
	}{
		{math.MaxUint32 - 2, 7},
		{5, 15},                                  // wrapped
		{2, 12},                                  // a slightly older stamp
		{0, -1},                                  // unknown
		{20, 30},                                 // which changed nothing
		{20 + 1<<31, 30 + 1<<31},                 // 24 days on
		{20 + 1<<31 + 1<<30, 30 + 1<<31 + 1<<30}, // and across the wrap again
	} {
		got := c.at(s.ms)
		if s.want < 0 {
			if got != 0 {
				t.Errorf("at(%d) = %v, want 0", s.ms, got)
			}
		} else if got-first != s.want*time.Millisecond {
			t.Errorf("at(%d) is %v after the first, want %v", s.ms, got-first, s.want*time.Millisecond)
		}
	}
}
