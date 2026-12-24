package main

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radlib/app/instance"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): no
// session or system bus, display, accessibility bus or IBus daemon of
// the user's is reachable, and tests that need a bus start their own
// with testutil.StartBus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// Notes does not run as a second copy beside one that has the lock, also
// when that one has stopped listening and is still saving (#303).
func TestHoldsLock(t *testing.T) {
	// As instance.Start wraps what sending returned.
	failed := func(err error) error { return fmt.Errorf("another instance is running: %w", err) }
	for _, c := range []struct {
		err  error
		want bool
	}{
		{failed(context.DeadlineExceeded), true},
		{failed(instance.ErrNotRunning), true},
		// No lock to be had at all: Notes runs without one.
		{errors.ErrUnsupported, false},
		{errors.New("instance: no safe runtime directory"), false},
		{nil, false},
	} {
		if got := holdsLock(c.err); got != c.want {
			t.Errorf("holdsLock(%v) = %v", c.err, got)
		}
	}
}
