//go:build darwin

package window

import (
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// cocoaClock counts the refreshes of the screen that a window is on. They
// come from a CADisplayLink, which macOS has for views since 14. Its calls
// are recorded, which ends the wait in nextEventMatchingMask
// (NotifyRecorded), and takeAppCall passes them on. Everything runs on the
// main thread.
//
// The link is silent while its window is minimized or on no screen. Frames
// then come at half the rate, by framePace's timer.
//
// The link is only in the run loop's default mode: a loop of AppKit's own,
// such as that of an open panel, would fill the table of recorded calls
// with them.
type cocoaClock struct {
	link    darwin.ID // retained; 0 until the first ask, and where there is none
	tried   bool
	ticks   uint64
	running bool // not paused
	asked   bool // since the last refresh
	idle    int  // refreshes since somebody asked
}

const selRefresh = "raduiRefresh:" // our own, for the display links

func (c *cocoaClock) now() (ticks uint64, running bool) { return c.ticks, c.running }

func (c *cocoaClock) ask() {
	c.asked = true
	if c.link != 0 && !c.running {
		c.link.Send("setPaused:", false)
		c.running, c.idle = true, 0
	}
}

// open makes the link for a window that is about to wait for a frame. The
// link holds target, which gets its calls.
func (c *cocoaClock) open(view, target, mode darwin.ID) {
	const sel = "displayLinkWithTarget:selector:"
	if c.tried {
		return
	}
	c.tried = true
	if target == 0 || !view.SendBool("respondsToSelector:", darwin.Sel(sel)) ||
		darwin.SetReply(selRefresh, darwin.Reply{Record: true}) != nil {
		return
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	l := view.Send(sel, target, darwin.Sel(selRefresh))
	if l == 0 {
		return
	}
	c.link = l.Retain()
	l.Send("setPaused:", true)
	l.Send("addToRunLoop:forMode:", darwin.Class("NSRunLoop").Send("mainRunLoop"), mode)
}

// tick is for a call of the link.
func (c *cocoaClock) tick() {
	c.ticks++
	if c.idle++; c.asked {
		c.asked, c.idle = false, 0
	}
	if c.idle >= idleRefreshes {
		c.rest()
	}
}

// rest stops the clock until somebody asks again.
func (c *cocoaClock) rest() {
	if c.running {
		c.link.Send("setPaused:", true)
		c.running = false
	}
}

func (c *cocoaClock) close() {
	if c.link != 0 {
		c.link.Send("invalidate") // lets go of the target too
		c.link.Release()
	}
	*c = cocoaClock{tried: true}
}

// wait has the next frame wait for its time.
func (cw *cocoaWindow) wait() {
	cw.clock.open(cw.view, cw.b.delegate.obj, cw.b.mode)
	p := &cw.pace
	due, first := p.shown+p.interval, !p.waiting
	p.wait(&cw.clock)
	// Without a link the time to paint must not slow a resize down (#128):
	// the frame counts from when it was due.
	if first && cw.clock.link == 0 && cw.b.sizing.win == cw && due < p.shown && due+p.interval > p.shown {
		p.shown = due
	}
}

// pollPace makes the window ready for the next frame when it is time.
func (cw *cocoaWindow) pollPace() {
	if !cw.pace.waiting {
		return
	}
	if _, due := cw.pace.due(&cw.clock, refreshTime()); !due {
		return
	}
	if cw.gpu.r != nil && cw.gpu.canvas == nil {
		cw.gpu.waiting = true // pollRender asks whether it has to
	} else {
		cw.w.frameReady = true
	}
}

// readInterval reads how long the window's screen shows a frame.
func (cw *cocoaWindow) readInterval() {
	scr := cw.win.Send("screen")
	if scr == 0 || !scr.SendBool("respondsToSelector:", darwin.Sel("maximumFramesPerSecond")) {
		return
	}
	if fps := scr.SendUint("maximumFramesPerSecond"); fps >= 24 && fps <= 1000 {
		cw.pace.interval = time.Second / time.Duration(fps)
	}
}
