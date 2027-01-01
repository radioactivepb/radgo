package widget

import (
	"context"
	"time"
)

// maxImageRetryWait is where the doubling waits between tries stop
// growing (a longer RetryWait is used as it is).
const maxImageRetryWait = time.Minute

// imageFailures is how many failed sources a cache remembers.
const imageFailures = 4096

// imageFailure is a source that failed, resting until a time.
type imageFailure struct {
	err   error
	until time.Time
}

// rest remembers that k's source failed, unless it was removed since.
func (c *ImageCache) rest(k imageKey, err error) {
	if c.failed == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen[k.src] == k.gen {
		c.failed.Add(k.src, imageFailure{err, c.now().Add(c.failedRest)})
	}
}

// resting returns the failure of a source whose rest has not ended.
func (c *ImageCache) resting(src any) (imageFailure, bool) {
	if c.failed == nil {
		return imageFailure{}, false
	}
	f, ok := c.failed.Get(src)
	if !ok || !c.now().Before(f.until) {
		return imageFailure{}, false
	}
	return f, true
}

// sleepImage waits for d, or until ctx is done.
func sleepImage(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
