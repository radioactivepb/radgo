package window

import (
	"sync/atomic"
	"testing"
	"time"
)

// testClock is a frameClock whose refreshes the test makes.
type testClock struct {
	frameClock
	next  chan bool
	woken chan bool
	calls atomic.Int32
}

func newTestClock() *testClock {
	c := &testClock{next: make(chan bool), woken: make(chan bool, 100)}
	c.refresh = func() bool { c.calls.Add(1); return <-c.next }
	c.wake = func() { c.woken <- true }
	return c
}

// tick makes a refresh that isn't too short, and waits until the clock has
// seen it.
func (c *testClock) tick(t *testing.T, ok bool) {
	t.Helper()
	time.Sleep(2 * shortRefresh)
	before, _ := c.now()
	c.next <- ok
	for range 1000 {
		if ticks, running := c.now(); ticks != before || !running {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("the clock doesn't see a refresh")
}

func TestFrameClock(t *testing.T) {
	c := newTestClock()
	if _, running := c.now(); running {
		t.Error("it runs before anybody asks")
	}
	c.ask()
	c.ask()
	c.tick(t, true)
	<-c.woken
	for range idleRefreshes {
		if _, running := c.now(); !running {
			t.Error("it stopped at once")
		}
		c.tick(t, true)
	}
	if ticks, running := c.now(); running || ticks != 1+idleRefreshes || len(c.woken) > 0 {
		t.Errorf("runs %v after %d refreshes, woke %d more", running, ticks, len(c.woken))
	}
	// The screen is turned off: those who wait hear of it, and nobody tries
	// for a while.
	c.ask()
	c.tick(t, false)
	<-c.woken
	calls := c.calls.Load()
	c.ask()
	if ticks, running := c.now(); running || ticks != 1+idleRefreshes || c.calls.Load() != calls {
		t.Errorf("runs %v with the screen off, %d refreshes", running, ticks)
	}
	c.mu.Lock()
	c.dead = 0
	c.mu.Unlock()
	c.ask()
	c.tick(t, true)
	<-c.woken
}

// Waiting that returns at once is no clock, and must not keep a core busy.
func TestFrameClockShort(t *testing.T) {
	calls := make(chan bool, 1000)
	woken := make(chan bool, 1000)
	c := &frameClock{refresh: func() bool { calls <- true; return true }, wake: func() { woken <- true }}
	c.ask()
	<-woken
	for range 100 {
		c.ask()
		time.Sleep(time.Millisecond)
	}
	if _, running := c.now(); running || len(calls) > 6 {
		t.Errorf("runs %v, %d calls", running, len(calls))
	}
}

func TestFramePace(t *testing.T) {
	const ms = time.Millisecond
	c := newTestClock()
	c.running = true // nothing starts it, the test sets the ticks
	p := framePace{interval: 10 * ms}
	p.wait(&c.frameClock)
	at := p.shown
	check := func(after time.Duration, want bool) {
		t.Helper()
		c.asked = false
		left, due := p.due(&c.frameClock, at+after)
		if due != want || !due && left <= 0 {
			t.Errorf("after %v: due %v, %v left", after, due, left)
		}
		if !due && !c.asked {
			t.Errorf("after %v: the next refresh wakes nobody", after)
		}
		if want {
			p.wait(&c.frameClock)
			p.shown = at + after // as if drawn in no time
		}
	}
	check(1*ms, false)
	c.ticks++
	check(2*ms, true) // the first refresh can be soon
	check(9*ms, false)
	c.ticks++
	check(12*ms, true)
	check(12*ms, false)
	c.ticks++ // of a faster screen
	check(16*ms, false)
	check(19*ms, true)
	check(35*ms, false) // no refresh, but the clock runs
	check(39*ms, true)
	c.running, c.dead = false, refreshTime()+time.Hour // now the time counts
	check(48*ms, false)
	check(49*ms, true)

	// After a rest, refreshes from before don't count.
	c.running = true
	p.due(&c.frameClock, at+time.Hour)
	c.ticks += 100
	p.begun = refreshTime() - time.Hour
	p.wait(&c.frameClock)
	if _, due := p.due(&c.frameClock, refreshTime()); due {
		t.Error("two frames after a rest for one refresh")
	}
	c.ticks++
	if _, due := p.due(&c.frameClock, refreshTime()); !due {
		t.Error("the frame after that doesn't come")
	}
}
