package player

import (
	"sync"
	"time"
)

const (
	clockSlack = 60 * time.Millisecond  // that the clock may be off the sound
	clockPull  = 400 * time.Millisecond // in which it comes most of the way back
)

// clock says what moment of the file it is. The position that a sound device
// tells moves in steps, too rough to choose pictures by; so the clock runs by
// itself and is drawn to the sound.
type clock struct {
	mu      sync.Mutex
	running bool
	base    time.Duration // the moment ...
	at      time.Time     // ... at this time
	speed   float64

	// sound returns the moment that is heard, or false without sound.
	sound func() (time.Duration, bool)
	// limit returns the moment that the clock without sound may not pass
	// yet, or false.
	limit func() (time.Duration, bool)
	// The clock starts when the sound has left the moment held.
	hold bool
	held time.Duration

	wall func() time.Time
}

func (c *clock) now() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sync()
}

func (c *clock) sync() time.Duration {
	if !c.running {
		return c.base
	}
	t := c.wall()
	dt := max(t.Sub(c.at), 0)
	now := c.base + time.Duration(float64(dt)*c.speed)
	if heard, ok := c.sound(); ok {
		if c.hold {
			if heard <= c.held {
				c.at = t
				return c.base
			}
			c.hold = false
			now = heard
		}
		switch off := heard - now; {
		case off > clockSlack:
			now = heard
		case off < -clockSlack: // the sound has stopped for lack of data
			now = max(heard+clockSlack, min(now, c.base))
		default:
			now += time.Duration(float64(off) * min(float64(dt)/float64(clockPull), 1))
		}
	} else if most, ok := c.limit(); ok && now > most {
		now = max(most, c.base)
	}
	c.base, c.at = now, t
	return now
}

// set moves the clock to t.
func (c *clock) set(t time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.base, c.at = t, c.wall()
	c.hold = false
}

func (c *clock) start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running {
		return
	}
	c.running, c.at = true, c.wall()
	c.held, c.hold = c.sound()
}

func (c *clock) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sync()
	c.running = false
}

func (c *clock) setSpeed(v float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sync()
	c.speed = v
}

func (c *clock) runs() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

// read returns the moment, whether the clock runs, and how fast. It must not
// be called with the lock of a screen held, since limit takes that.
func (c *clock) read() (now time.Duration, runs bool, speed float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sync(), c.running, c.speed
}
