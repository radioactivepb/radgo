package terminal

import (
	"sync"

	"git.radon.win/radon/radgo/radui/widget"
)

// inbox carries bytes from other goroutines (an Output's writers, a
// View's reader) to the UI goroutine. Together they queue at most max
// bytes, counted until the screen has taken them; past that, put
// blocks. Bytes are taken only while the widget is in a window.
type inbox struct {
	c    *core
	conv func([]byte) []byte // applied on the UI goroutine; nil for none

	mu      sync.Mutex
	cond    *sync.Cond
	root    *widget.Root
	buf     []byte
	posted  bool
	pending int
	total   int64 // bytes ever queued
	max     int
	end     func() // runs once everything before it is on the screen
}

func newInbox(c *core, max int, conv func([]byte) []byte) *inbox {
	q := &inbox{c: c, max: max, conv: conv}
	q.cond = sync.NewCond(&q.mu)
	return q
}

// put queues p, blocking while the queue is full. It returns how much
// it queued and false if closed() became true while it waited.
// closed is called with q.mu held.
func (q *inbox) put(p []byte, closed func() bool) (int, bool) {
	n := 0
	q.mu.Lock()
	defer q.mu.Unlock()
	for n < len(p) {
		for !closed() && q.pending > 0 && q.pending >= q.max {
			q.cond.Wait()
		}
		if closed() {
			return n, false
		}
		k := min(len(p)-n, q.max-q.pending)
		q.buf = append(q.buf, p[n:n+k]...)
		q.pending += k
		q.total += int64(k)
		n += k
		q.wake()
	}
	return n, true
}

// finish runs end on the UI goroutine once everything queued before it
// is on the screen.
func (q *inbox) finish(end func()) {
	q.mu.Lock()
	q.end = end
	q.wake()
	q.mu.Unlock()
}

// broadcast wakes blocked puts, to look at their closed condition.
func (q *inbox) broadcast() {
	q.mu.Lock()
	q.cond.Broadcast()
	q.mu.Unlock()
}

// wake posts a take to the UI goroutine. q.mu is held.
func (q *inbox) wake() {
	if q.posted || q.root == nil || (len(q.buf) == 0 && q.end == nil) {
		return
	}
	q.posted = true
	q.root.Post(q.take)
}

// take moves the queued bytes to the screen's feed. UI goroutine.
func (q *inbox) take() {
	q.mu.Lock()
	b, end := q.buf, q.end
	q.buf, q.end, q.posted = nil, nil, false
	q.mu.Unlock()
	if n := len(b); n > 0 {
		if q.conv != nil {
			b = q.conv(b)
		}
		q.c.enqueue(b, func() {
			q.mu.Lock()
			q.pending -= n
			q.cond.Broadcast()
			q.mu.Unlock()
		})
	}
	if end != nil {
		q.c.enqueue(nil, end)
	}
}

// attached records the widget's Root and takes what waited for it.
func (q *inbox) attached(r *widget.Root) {
	q.mu.Lock()
	q.root = r
	q.posted = false
	q.mu.Unlock()
	q.take()
}

// taken reports how many bytes were ever queued, and whether all of
// them are on the screen.
func (q *inbox) taken() (total int64, all bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.total, q.pending == 0
}
