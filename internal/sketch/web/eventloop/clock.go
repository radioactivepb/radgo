package eventloop

import (
	"container/heap"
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
// value is ready to use and safe for concurrent use.
type SystemClock struct{}

// Now returns time.Now().
func (SystemClock) Now() time.Time { return time.Now() }

// AfterFunc wraps time.AfterFunc; f runs on its own goroutine.
func (SystemClock) AfterFunc(d time.Duration, f func()) func() bool {
	return time.AfterFunc(d, f).Stop
}

// VirtualClock is a manual clock for deterministic tests. Time moves only
// through Advance (or Loop.Advance, which calls it). Callbacks registered
// with AfterFunc run synchronously inside Advance, on the goroutine that
// called Advance, in deadline order and, for equal deadlines,
// registration order. All methods are safe for concurrent use, but
// callbacks run on Advance's goroutine, so a loop driven by a
// VirtualClock should have Advance called only by its owner (Loop.Advance
// enforces that). The zero value starts at the zero time.Time; use
// NewVirtualClock for another start.
type VirtualClock struct {
	mu   sync.Mutex
	now  time.Time
	seq  uint64
	wait vheap
}

type vtimer struct {
	at    time.Time
	seq   uint64
	f     func()
	index int // position in the heap; -1 when removed
}

// vheap orders pending callbacks by (deadline, registration); it
// implements heap.Interface.
type vheap []*vtimer

// Len implements heap.Interface.
func (h vheap) Len() int { return len(h) }

// Less orders by deadline, then registration.
func (h vheap) Less(i, j int) bool {
	if !h[i].at.Equal(h[j].at) {
		return h[i].at.Before(h[j].at)
	}
	return h[i].seq < h[j].seq
}

// Swap implements heap.Interface and keeps index current.
func (h vheap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}

// Push implements heap.Interface.
func (h *vheap) Push(x any) {
	t := x.(*vtimer)
	t.index = len(*h)
	*h = append(*h, t)
}

// Pop implements heap.Interface and marks the timer removed.
func (h *vheap) Pop() any {
	old := *h
	t := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	t.index = -1
	return t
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
// Advance(0). stop removes the callback from the clock at once and
// reports whether it was still pending.
func (c *VirtualClock) AfterFunc(d time.Duration, f func()) func() bool {
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	t := &vtimer{at: c.now.Add(d), seq: c.seq, f: f}
	heap.Push(&c.wait, t)
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if t.index < 0 {
			return false
		}
		heap.Remove(&c.wait, t.index)
		return true
	}
}

// Next returns the earliest pending deadline and true, or false if no
// callback is pending.
func (c *VirtualClock) Next() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.wait) == 0 {
		return time.Time{}, false
	}
	return c.wait[0].at, true
}

// Pending returns the number of registered callbacks not yet run or
// stopped.
func (c *VirtualClock) Pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.wait)
}

// Advance moves the clock forward by d (negative counts as zero). It
// runs each due callback in order, with Now set to that callback's
// deadline and the clock's lock released, then sets Now to the end time
// unless the clock is already past it (a callback, or another goroutine,
// may advance it further while the lock is released; Now never moves
// backwards). Callbacks may register new ones; those due within the
// window run in the same call.
func (c *VirtualClock) Advance(d time.Duration) {
	if d < 0 {
		d = 0
	}
	c.mu.Lock()
	end := c.now.Add(d)
	for len(c.wait) > 0 && !c.wait[0].at.After(end) {
		t := heap.Pop(&c.wait).(*vtimer)
		if t.at.After(c.now) {
			c.now = t.at
		}
		c.mu.Unlock()
		t.f()
		c.mu.Lock()
	}
	if end.After(c.now) {
		c.now = end
	}
	c.mu.Unlock()
}
