package testutil

import (
	"testing"
	"time"
)

func TestCost(t *testing.T) {
	if processTime() < 0 {
		t.Skip("the processor time cannot be read here")
	}
	// Waiting is not work, work is.
	if d := Cost(func() { time.Sleep(200 * time.Millisecond) }); d >= 150*time.Millisecond {
		t.Errorf("a sleep of 200 ms cost %v", d)
	}
	// Windows counts processor time in ticks of 15.6 ms, for each thread that
	// runs at a tick, so the clock may show a few ticks less.
	work := func() {
		for start := processTime(); processTime()-start < 200*time.Millisecond; {
			spin(1 << 16)
		}
	}
	if d := Cost(work); d < 100*time.Millisecond {
		t.Errorf("200 ms of work cost %v", d)
	}
}
