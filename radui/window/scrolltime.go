package window

import (
	"math"
	"time"
)

// msClock turns the 32-bit milliseconds that Wayland, X11 and Windows
// stamp events with, which wrap after 49.7 days, into a ScrollEvent.Time
// that goes on. The zero value is ready.
type msClock struct {
	last uint32
	ms   int64
	set  bool
}

// at returns the time of an event stamped ms, or zero (unknown) for a
// stamp of 0, which X11 puts on events that other programs send.
func (c *msClock) at(ms uint32) time.Duration {
	if ms == 0 {
		return 0
	}
	if !c.set {
		c.set, c.last, c.ms = true, ms, int64(ms)
	}
	step := ms - c.last // wraps as the stamps do
	d := int64(step)
	if step > math.MaxUint32-60_000 {
		d -= 1 << 32 // a slightly older stamp, not 49 days later
	}
	c.last, c.ms = ms, c.ms+d
	return time.Duration(c.ms) * time.Millisecond
}
