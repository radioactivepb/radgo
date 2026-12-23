package volume

import (
	"context"
	"time"
)

// tick fires every interval until ctx ends or stop is called.
func tick(ctx context.Context, interval time.Duration) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(ch)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stopped:
				return
			case <-t.C:
				select {
				case ch <- struct{}{}:
				default:
				}
			}
		}
	}()
	return ch, func() { close(stopped) }
}
