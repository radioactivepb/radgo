//go:build unix

package portal

import (
	"context"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// callbacks calls the program's watch functions, one at a time and in
// order, on a goroutine apart from the bus's handler goroutine: that
// one delivers the Response every request waits for, so a function
// making a request on it would never get one. The goroutine ends when
// nothing is left to call.
type callbacks struct {
	mu      sync.Mutex
	queue   []func()
	running bool
	closed  bool
}

// maxCallbacks bounds the calls waiting for a slow watch function; past
// it the oldest is dropped.
const maxCallbacks = 1024

func (c *callbacks) add(f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	if len(c.queue) >= maxCallbacks {
		c.queue = c.queue[1:]
	}
	c.queue = append(c.queue, f)
	if !c.running {
		c.running = true
		go c.run()
	}
}

func (c *callbacks) run() {
	for {
		c.mu.Lock()
		if len(c.queue) == 0 {
			c.running = false
			c.mu.Unlock()
			return
		}
		f := c.queue[0]
		c.queue[0] = nil
		c.queue = c.queue[1:]
		c.mu.Unlock()
		f()
	}
}

func (c *callbacks) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed, c.queue = true, nil
}

// watch subscribes the program's function f to the signals m matches.
func (p *Portal) watch(m dbus.Match, f func(*dbus.Message)) (stop func(), err error) {
	var stopped atomic.Bool
	cancel, err := p.bus.Subscribe(context.Background(), m, func(msg *dbus.Message) {
		p.calls.add(func() {
			if !stopped.Load() {
				f(msg)
			}
		})
	})
	if err != nil {
		return nil, err
	}
	return func() {
		stopped.Store(true)
		cancel()
	}, nil
}
