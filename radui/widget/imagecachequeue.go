package widget

import (
	"context"
	"errors"
	"slices"
	"time"
)

// errImageDropped ends a load that newer ones pushed out of a queue
// bounded by ImageCacheOptions.MaxQueued. Only AsyncImages see it.
var errImageDropped = errors.New("widget: image load dropped from the queue")

// imageAskAgain is how long after its load was dropped an AsyncImage
// still in view repaints, to ask again.
const imageAskAgain = 100 * time.Millisecond

// imageAsk is what the callers waiting for one picture have asked.
type imageAsk struct {
	callers int
	keep    int    // callers that cannot ask again: do not drop
	seq     uint64 // the newest ask
}

// imageQueue holds the loads waiting for a slot, under ImageCache.mu.
type imageQueue struct {
	free    int // slots not taken
	max     int // bound on the droppable loads waiting; 0 or less: none
	waiting []*imageWaiter
}

type imageWaiter struct {
	k     imageKey
	ready chan bool // true: a slot is yours; false: dropped
}

// asked returns the number of the newest ask for k and whether the load
// may be dropped. c.mu is held.
func (c *ImageCache) asked(k imageKey) (seq uint64, droppable bool) {
	if a := c.loading[k]; a != nil {
		return a.seq, a.keep == 0
	}
	return 0, true // nobody waits any more
}

// acquire takes a slot for the load of k, waiting behind those asked for
// after it.
func (c *ImageCache) acquire(ctx context.Context, k imageKey) error {
	q := &c.queue
	c.mu.Lock()
	if q.free > 0 {
		q.free--
		c.mu.Unlock()
		return nil
	}
	w := &imageWaiter{k: k, ready: make(chan bool, 1)}
	q.waiting = append(q.waiting, w)
	if q.max > 0 {
		n, oldest, first := 0, -1, uint64(0)
		for i, x := range q.waiting {
			seq, droppable := c.asked(x.k)
			if !droppable {
				continue
			}
			n++
			if oldest < 0 || seq < first {
				oldest, first = i, seq
			}
		}
		if n > q.max {
			q.waiting[oldest].ready <- false
			q.waiting = slices.Delete(q.waiting, oldest, oldest+1)
		}
	}
	c.mu.Unlock()
	select {
	case ok := <-w.ready:
		if !ok {
			return errImageDropped
		}
		return nil
	case <-ctx.Done():
	}
	c.mu.Lock()
	i := slices.Index(q.waiting, w)
	if i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
	}
	c.mu.Unlock()
	if i < 0 && <-w.ready {
		c.release() // the slot came as ctx ended
	}
	return ctx.Err()
}

// release gives the slot to the load asked for last.
func (c *ImageCache) release() {
	q := &c.queue
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(q.waiting) == 0 {
		q.free++
		return
	}
	next, last := 0, uint64(0)
	for i, w := range q.waiting {
		if seq, _ := c.asked(w.k); seq >= last {
			next, last = i, seq
		}
	}
	q.waiting[next].ready <- true
	q.waiting = slices.Delete(q.waiting, next, next+1)
}
