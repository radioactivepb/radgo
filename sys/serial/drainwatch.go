package serial

import (
	"fmt"
	"time"
)

// drainWatch decides when a Drain that polls the output queue (the
// Windows backend) has stalled: the queue has not dropped below its
// smallest size so far for stall.
type drainWatch struct {
	stall time.Duration
	least uint32    // smallest queue size seen; 0 before the first look
	since time.Time // when least was set
}

// check takes the queue size seen at now. It reports done when the queue
// is empty, and an error matching ErrDrainStalled once it has not shrunk
// for w.stall.
func (w *drainWatch) check(queued uint32, now time.Time) (done bool, err error) {
	switch {
	case queued == 0:
		return true, nil
	case w.since.IsZero() || queued < w.least:
		w.least, w.since = queued, now
	case now.Sub(w.since) >= w.stall:
		return false, fmt.Errorf("%w: %d bytes still queued after %v", ErrDrainStalled, queued, w.stall)
	}
	return false, nil
}
