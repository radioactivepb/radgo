package seekat

import (
	"math"
	"testing"
	"time"
)

func TestBefore(t *testing.T) {
	for _, c := range []struct {
		t       time.Duration
		preroll int64
		want    time.Duration
	}{
		{time.Second, 80e6, 920 * time.Millisecond},
		{0, 80e6, -80 * time.Millisecond},
		{-time.Second, 0, -time.Second},
		{time.Second, -5, time.Second},
		{math.MinInt64, math.MaxInt64, -2 * limit},
		{math.MaxInt64, math.MinInt64, math.MaxInt64},
	} {
		if got := Before(c.t, c.preroll); got != c.want {
			t.Errorf("Before(%d, %d) = %d, want %d", c.t, c.preroll, got, c.want)
		}
	}
}
