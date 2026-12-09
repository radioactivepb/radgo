package serial

import (
	"errors"
	"testing"
	"time"
)

func TestDrainWatch(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }

	// A queue that keeps shrinking never stalls, however long it takes.
	w := drainWatch{stall: time.Second}
	for i, q := range []uint32{4000, 3000, 2000, 1000} {
		if done, err := w.check(q, at(900*i)); done || err != nil {
			t.Fatalf("shrinking queue at step %d: %v %v", i, done, err)
		}
	}
	if done, err := w.check(0, at(3700)); !done || err != nil {
		t.Fatalf("empty queue: %v %v", done, err)
	}

	// A queue stuck at one size (or growing) stalls after a second.
	w = drainWatch{stall: time.Second}
	w.check(10, at(0))
	if _, err := w.check(10, at(999)); err != nil {
		t.Fatalf("stalled early: %v", err)
	}
	if _, err := w.check(12, at(1000)); !errors.Is(err, ErrDrainStalled) {
		t.Fatalf("stuck queue: %v, want ErrDrainStalled", err)
	}
}
