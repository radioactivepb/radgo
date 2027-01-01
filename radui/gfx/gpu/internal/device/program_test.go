package device

import (
	"testing"
	"time"
)

// A run that is over within a tick did take a time. Without one an effect with
// a layer of a few pixels would never learn what it costs, and stay small.
func TestTicks(t *testing.T) {
	for _, c := range []struct {
		n    uint64
		tick float64
		want time.Duration
	}{
		{0, 80, 80}, {0, 0.5, 1}, {3, 80, 240}, {1000, 0.5, 500}, {1 << 40, 1, 0},
	} {
		if got := Ticks(c.n, c.tick); got != c.want {
			t.Errorf("%d ticks of %v ns: %v, want %v", c.n, c.tick, got, c.want)
		}
	}
}
