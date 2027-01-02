package install

import (
	"errors"
	"testing"
	"time"
)

func TestPatience(t *testing.T) {
	busy, broken := errors.New("busy"), errors.New("broken")
	old := held
	t.Cleanup(func() { held = old })
	held = func(err error) bool { return errors.Is(err, busy) }

	var p patience
	calls := 0
	times := func(n int, then error) func() error {
		calls = 0
		return func() error {
			if calls++; calls <= n {
				return busy
			}
			return then
		}
	}
	if err := p.again(times(3, nil)); err != nil || calls != 4 {
		t.Errorf("a moment: %v after %d calls", err, calls)
	}
	if err := p.again(times(0, broken)); err != broken || calls != 1 {
		t.Errorf("another error: %v after %d calls", err, calls)
	}
	if p.vain != 0 {
		t.Errorf("in vain: %v", p.vain)
	}
	// What was spent in vain counts, and with all of it gone a step is
	// tried once.
	p.vain = heldAll - 20*time.Millisecond
	if err := p.again(times(1<<30, nil)); err != busy || p.vain < heldAll {
		t.Errorf("held for good: %v, in vain %v", err, p.vain)
	}
	if err := p.again(times(1<<30, nil)); err != busy || calls != 1 {
		t.Errorf("no patience left: %v after %d calls", err, calls)
	}
}
