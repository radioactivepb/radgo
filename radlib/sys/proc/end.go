package proc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"time"
)

// endSettle is how long End waits for a process to end after the system
// has refused to end it, before it reports the refusal. Windows answers
// "Access is denied" for a process that is just exiting.
const endSettle = 2 * time.Second

// End ends the process p, as List or Find saw it, and only that process:
// its descendants are left running (EndTree ends those too). It signals p
// gracefully (see the package doc), waits up to grace for it to end, then
// forces it and waits until it is gone. A grace of zero forces at once.
//
// On Windows, End does not close the window of a console, which would end
// everything that runs in that console: a console program is forced after
// grace. Only visible windows are asked, as with EndTree.
//
// End does nothing and returns nil when p has ended (a zombie counts as
// ended, and so on Linux does a process whose main thread has ended while
// others run on), and when p.PID now belongs to a process with another start
// time: that one is not p. It also returns nil when the system refuses to
// signal p but p is gone shortly afterwards; the refusal is returned (one
// matching fs.ErrPermission for lack of rights) only if p stays. A p with
// a zero Start cannot be told from another process under its PID: End
// leaves it alone and returns an error matching fs.ErrInvalid. That is also
// the answer, in place of fs.ErrPermission, for a process on Windows that the
// caller may not even query, as its Start is zero. If ctx ends first, the
// error wraps ctx.Err(), and p may still be running.
//
// Take p from this program's own List or Find. Linux counts start times
// from the system's boot time, which shifts when the clock is set, so a
// Process saved by an earlier run of a program may no longer match, and
// End then takes it for gone. On Linux before 5.3, and on macOS, a small
// window remains between the check of the start time and the signal.
//
// Experimental: new in 0.7.
func End(ctx context.Context, p Process, grace time.Duration) error {
	return endOne(ctx, p, grace, endSignal, endSettle)
}

// endOne is End with the signalling and the settling time for tests to
// replace.
func endOne(ctx context.Context, p Process, grace time.Duration, signal func(Process, bool) error, settle time.Duration) error {
	if p.Start.IsZero() {
		return fmt.Errorf("proc: end %d: start time unknown: %w", p.PID, fs.ErrInvalid)
	}
	if p.PID <= 0 {
		return nil
	}
	if done, err := ended(p); done || err != nil {
		return err
	}
	canceled := func(err error) error { return fmt.Errorf("proc: end %d: %w", p.PID, err) }
	if err := ctx.Err(); err != nil {
		return canceled(err)
	}
	gone := func() bool {
		done, _ := ended(p) // an error says nothing: look again
		return done
	}
	// waitFor reports whether p ended within d.
	waitFor := func(d time.Duration) (bool, error) {
		c, cancel := context.WithTimeout(ctx, d)
		defer cancel()
		if pollUntil(c, gone) == nil {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return false, canceled(err)
		}
		return gone(), nil
	}
	if grace > 0 {
		// A refusal for lack of rights would recur when forcing, which
		// reports it: there is nothing to wait for.
		if err := signal(p, false); !errors.Is(err, fs.ErrPermission) {
			if done, err := waitFor(grace); done || err != nil {
				return err
			}
		}
	}
	if refused := signal(p, true); refused != nil {
		done, err := waitFor(settle)
		if done || err != nil {
			return err
		}
		return refused
	}
	if err := pollUntil(ctx, gone); err != nil {
		return canceled(ctx.Err())
	}
	return nil
}

// ended reports whether p is gone: no process has its PID, or it is a
// zombie, or the PID belongs to another process. p.Start must not be zero.
func ended(p Process) (bool, error) {
	q, err := find(p.PID)
	switch {
	case errors.Is(err, ErrNotFound):
		return true, nil
	case err != nil:
		return false, err
	case q.Zombie:
		return true, nil
	case q.Start.IsZero():
		// The system will not say. macOS answers like this for a
		// zombie; elsewhere do not take it for another process, so that
		// signalling it reports why it cannot be reached.
		return runtime.GOOS == "darwin", nil
	}
	return !sameStart(p, q), nil
}
