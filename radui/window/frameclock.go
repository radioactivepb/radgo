package window

import (
	"sync"
	"time"
)

// refreshes counts the refreshes of a screen.
type refreshes interface {
	// ask has the backend woken after the next refresh.
	ask()
	// now returns how many refreshes there were, and whether they are
	// being counted.
	now() (ticks uint64, running bool)
}

// frameClock counts the refreshes of the screen, for a backend that isn't
// told when to draw. It runs only while windows wait for their next frame.
type frameClock struct {
	// refresh waits for the next refresh. It reports false if there is
	// none to wait for, as when the screen is off.
	refresh func() bool
	wake    func() // called after a refresh that somebody waits for

	mu      sync.Mutex
	ticks   uint64
	running bool
	asked   bool          // since the last refresh
	dead    time.Duration // until then there is no use in trying again
}

const (
	// A refresh that comes sooner than this isn't one, unless the clock has
	// just been started. The fastest screens have 1000 a second.
	shortRefresh = 900 * time.Microsecond
	// The clock goes on for some refreshes after the last window asked, so
	// that it isn't started anew for each frame of an animation.
	idleRefreshes = 5
	deadPause     = time.Second
)

// ask has the clock wake the backend after the next refresh.
func (c *frameClock) ask() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked = true
	if !c.running && c.refresh != nil && refreshTime() >= c.dead {
		c.running = true
		go c.run()
	}
}

// now returns how many refreshes there were, and whether the clock runs.
func (c *frameClock) now() (ticks uint64, running bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ticks, c.running
}

func (c *frameClock) run() {
	short, idle := 0, 0
	for {
		begin := refreshTime()
		ok := c.refresh()
		if refreshTime()-begin < shortRefresh {
			short++
		} else {
			short = 0
		}
		c.mu.Lock()
		asked := c.asked
		c.asked = false
		if asked {
			idle = 0
		} else {
			idle++
		}
		c.ticks++
		switch {
		case !ok || short > 1:
			c.ticks-- // this was none
			c.dead = refreshTime() + deadPause
			c.running = false
		case idle >= idleRefreshes:
			c.running = false
		}
		running := c.running
		c.mu.Unlock()
		if asked {
			c.wake()
		}
		if !running {
			return
		}
	}
}

// framePace says when a window may draw its next frame. Its times are those
// of refreshTime.
type framePace struct {
	waiting  bool
	interval time.Duration // between refreshes of the window's screen
	tick     uint64        // the refresh that the last frame was drawn after
	begun    time.Duration // when that was
	shown    time.Duration // when that frame was presented
}

// wait has the next frame wait for its time. It is called when one was
// presented.
func (p *framePace) wait(c refreshes) {
	if !p.waiting {
		now := refreshTime()
		p.waiting, p.shown = true, now
		if ticks, running := c.now(); !running || now-p.begun > 2*p.interval || p.begun == 0 {
			// The first frame after a rest: refreshes before it don't count.
			p.tick, p.begun = ticks, now-p.interval
		}
	}
	c.ask()
}

// due reports whether the next frame may be drawn, and ends the wait then.
// Otherwise left is how long it takes at most.
func (p *framePace) due(c refreshes, now time.Duration) (left time.Duration, due bool) {
	if left = p.left(c, now); left > 0 {
		c.ask() // the refresh that the last wait asked for may be over
		return left, false
	}
	p.waiting, p.begun = false, now
	p.tick, _ = c.now()
	return 0, true
}

// left is how long it takes at most until the next frame may be drawn.
func (p *framePace) left(c refreshes, now time.Duration) time.Duration {
	ticks, running := c.now()
	// The clock can be that of a faster screen than the window's.
	if ticks != p.tick && now-p.begun >= p.interval*6/10 {
		return 0
	}
	// Without a clock, and if it stops, the time has to do.
	left := p.shown + p.interval - now
	if running {
		left += p.interval
	}
	return max(left, 0)
}
