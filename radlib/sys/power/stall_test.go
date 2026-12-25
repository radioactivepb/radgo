//go:build linux

package power

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// A receiver that falls behind stalls Watch for a few seconds. The tick
// waiting by then carries the time it was due: taking that for the time
// now made the stall look like sleep, and sent Resumed.
func TestWatchStallIsNotSleep(t *testing.T) {
	root := t.TempDir()
	supply := func(percent int) {
		writeSupply(t, root, "BAT0", fmt.Sprintf("POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_CAPACITY=%d\n", percent))
	}
	supply(100)
	kick := make(chan struct{})
	oldRoot, oldChange := sysfsRoot, changeEvents
	sysfsRoot = root
	changeEvents = func(context.Context) (<-chan struct{}, func()) { return kick, func() {} }
	defer func() { sysfsRoot, changeEvents = oldRoot, oldChange }()

	ctx, cancel := context.WithCancel(context.Background())
	ch, err := Watch(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		for range ch {
		}
	}()
	// Fill the channel, and one more: Watch is then stuck sending.
	for n := 1; n <= cap(ch)+1; n++ {
		want := min(n, cap(ch))
		supply(100 - n)
		select {
		case kick <- struct{}{}:
		case <-time.After(5 * time.Second):
			t.Fatal("Watch does not take the change")
		}
		for end := time.Now().Add(5 * time.Second); len(ch) < want; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%d events, want %d", len(ch), want)
			}
		}
	}
	time.Sleep(6 * time.Second) // longer than what counts as sleep
	for end := time.After(2 * time.Second); ; {
		select {
		case ev := <-ch:
			if ev.Kind != Changed {
				t.Fatalf("event %+v without any sleep", ev)
			}
		case <-end:
			return
		}
	}
}
