// Package deadline implements net.Conn style deadlines for connections
// built on channels: a Timer whose Done channel closes when the deadline
// passes, and that can be reset any number of times.
package deadline

import (
	"sync"
	"time"
)

// Timer is a resettable deadline. The zero value has no deadline.
type Timer struct {
	mu    sync.Mutex
	t     *time.Timer
	done  chan struct{}
	fired bool
}

func (d *Timer) init() {
	if d.done == nil {
		d.done = make(chan struct{})
	}
}

// Set sets the deadline. A zero time clears it; a past time fires at once.
func (d *Timer) Set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	if d.t != nil {
		d.t.Stop()
		d.t = nil
	}
	if d.fired {
		d.done = make(chan struct{})
		d.fired = false
	}
	if t.IsZero() {
		return
	}
	dur := time.Until(t)
	if dur <= 0 {
		close(d.done)
		d.fired = true
		return
	}
	done := d.done
	var tm *time.Timer
	tm = time.AfterFunc(dur, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.t == tm && d.done == done && !d.fired {
			close(done)
			d.fired = true
		}
	})
	d.t = tm
}

// Done returns a channel that is closed when the current deadline passes.
// Fetch it again after Set, since Set may replace it.
func (d *Timer) Done() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	return d.done
}

// Error is the net.Error returned when a deadline passes.
type Error struct{}

func (Error) Error() string   { return "i/o timeout" }
func (Error) Timeout() bool   { return true }
func (Error) Temporary() bool { return true }
