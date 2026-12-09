package eventloop

import (
	"sort"
	"sync"
	"time"
)

// Clock is the loop's source of time. Implementations must be safe for
// concurrent use.
type Clock interface {
	// Now returns the current time. It must not go backwards.
	Now() time.Time
	// AfterFunc calls f, on some goroutine, once the clock reaches
	// Now()+d, like time.AfterFunc. stop prevents the call and reports
	// whether it did.
	AfterFunc(d time.Duration, f func()) (stop func() bool)
}

// SystemClock is the real clock: time.Now and time.AfterFunc. The zero
// value is ready to use.
type SystemClock struct{}

// Now returns time.Now().
func (SystemClock) Now() time.Time { return time.Now() }

// AfterFunc wraps time.AfterFunc.
func (SystemClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

// VirtualClock is a manual clock for deterministic tests. Time moves only
// through Advance (or Loop.Advance). Callbacks registered with AfterFunc
// run synchronously inside Advance, on its goroutine, in deadline order
// and, for equal deadlines, registration order. The zero value starts at
// the zero time.Time; use NewVirtualClock for another start. It is safe
// for concurrent use.
type VirtualClock struct {
	mu   sync.Mutex
	now  time.Time
	seq  uint64
	wait []*vtimer
}

type vtimer struct {
	at   time.Time
	seq  uint64
	f    func()
	dead bool
}

// NewVirtualClock returns a VirtualClock set to start.
func NewVirtualClock(start time.Time) *VirtualClock {
	return &VirtualClock{now: start}
}

// Now returns the clock's current time.
func (c *VirtualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// AfterFunc registers f to run when Advance reaches Now()+d. A negative d
// counts as zero; such a callback runs at the next Advance, even
// Advance(0).
func (c *VirtualClock) AfterFunc(d time.Duration, f func()) func() bool {
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	t := &vtimer{at: c.now.Add(d), seq: c.seq, f: f}
	c.wait = append(c.wait, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if t.dead {
			return false
		}
		t.dead = true
		return true
	}
}

// Next returns the earliest pending deadline and true, or false if no
// callback is pending.
func (c *VirtualClock) Next() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sortLocked()
	for _, t := range c.wait {
		if !t.dead {
			return t.at, true
		}
	}
	return time.Time{}, false
}

// Advance moves the clock forward by d (negative counts as zero). It
// runs each due callback in order, with Now set to that callback's
// deadline, then sets Now to the end time. Callbacks may register new
// ones; those due within the window run in the same call.
func (c *VirtualClock) Advance(d time.Duration) {
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	end := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		c.sortLocked()
		var next *vtimer
		for len(c.wait) > 0 {
			t := c.wait[0]
			if t.dead {
				c.wait = c.wait[1:]
				continue
			}
			if !t.at.After(end) {
				next = t
				c.wait = c.wait[1:]
				t.dead = true
				if t.at.After(c.now) {
					c.now = t.at
				}
			}
			break
		}
		if next == nil {
			c.now = end
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		next.f()
	}
}

func (c *VirtualClock) sortLocked() {
	sort.SliceStable(c.wait, func(i, j int) bool {
		a, b := c.wait[i], c.wait[j]
		if !a.at.Equal(b.at) {
			return a.at.Before(b.at)
		}
		return a.seq < b.seq
	})
}
