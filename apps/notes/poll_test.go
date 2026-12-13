package main

import (
	"testing"
	"time"
)

// pollRepeatedly polls on every fire, re-arms, and stop cancels the
// timer pending at that moment (#109).
func TestPollRepeatedly(t *testing.T) {
	type timer struct {
		fn        func()
		cancelled bool
	}
	var timers []*timer
	after := func(d time.Duration, fn func()) func() {
		if d != trayPollEvery {
			t.Errorf("interval %v, want %v", d, trayPollEvery)
		}
		tm := &timer{fn: fn}
		timers = append(timers, tm)
		return func() { tm.cancelled = true }
	}
	polls := 0
	stop := pollRepeatedly(after, trayPollEvery, func() { polls++ })
	if len(timers) != 1 || polls != 0 {
		t.Fatalf("after arming: %d timers, %d polls; want 1, 0", len(timers), polls)
	}
	for i := 1; i <= 3; i++ {
		timers[len(timers)-1].fn()
		if polls != i || len(timers) != i+1 {
			t.Fatalf("fire %d: %d polls, %d timers", i, polls, len(timers))
		}
	}
	stop()
	for i, tm := range timers {
		if want := i == len(timers)-1; tm.cancelled != want {
			t.Errorf("timer %d cancelled = %v, want %v", i, tm.cancelled, want)
		}
	}
}
