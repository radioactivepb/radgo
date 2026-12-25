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
	work := func() {
		for start := processTime(); processTime()-start < 50*time.Millisecond; {
			spin(1 << 16)
		}
	}
	if d := Cost(work); d < 40*time.Millisecond {
		t.Errorf("50 ms of work cost %v", d)
	}
}
