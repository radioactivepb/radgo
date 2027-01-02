package airplay

import (
	"sync"
	"time"
)

// clock is the Sender's time: it starts at 0 and runs with the computer's,
// or, once a speaker's own clock is followed, at the rate of that. So the
// distance between the two stays the same for hours, and the speaker never
// has to be told of a new one.
type clock struct {
	start time.Time

	mu   sync.Mutex
	at   time.Duration // raw time of the last steer
	add  time.Duration // now less raw at that time
	rate float64       // what add grows by in a unit of raw time
}

// maxSteer is more than two clocks with quartz are ever apart.
const maxSteer = 300e-6

func newClock() *clock { return &clock{start: time.Now()} }

// raw is the computer's time since the start.
func (c *clock) raw() time.Duration { return time.Since(c.start) }

func (c *clock) now() time.Duration { return c.of(c.raw()) }

// of is the Sender's time at a raw time.
func (c *clock) of(raw time.Duration) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ofLocked(raw)
}

func (c *clock) ofLocked(raw time.Duration) time.Duration {
	return raw + c.add + time.Duration(c.rate*float64(raw-c.at))
}

// steer has the clock run faster by rate from the raw time on.
func (c *clock) steer(raw time.Duration, rate float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.add, c.at = c.ofLocked(raw)-raw, raw
	c.rate = min(max(rate, -maxSteer), maxSteer)
}

// unix is a time of the clock in ns since 1970.
func (c *clock) unix(t time.Duration) int64 { return c.start.UnixNano() + int64(t) }

// ntp is a time of the clock as an NTP timestamp.
func (c *clock) ntp(t time.Duration) uint64 {
	const epoch = 2208988800 // 1900 to 1970
	ns := uint64(c.unix(t))
	return (ns/1e9+epoch)<<32 | (ns%1e9)<<32/1e9
}

// follower measures a speaker's clock by the Syncs that it sends.
//
// A Sync that is held up on its way makes that clock look slow, never fast.
// So the best of each 8 counts, which come in a second, and a line through
// the best ones of the last two minutes gives the clock's rate.
type follower struct {
	master [8]byte // whose time the speaker passes on
	seq    uint16  // of the last Sync
	at     time.Duration
	open   bool  // it waits for its Follow_Up
	fix    int64 // its correction in ns

	n    int           // Syncs since the last reset
	last time.Duration // when the last one was complete, raw
	low  int           // Syncs in a row that were far too late
	old  bool          // it is from before the speaker left, see ptpPeer

	best  clockPoint
	inSec int
	pts   []clockPoint
	fit   clockPoint
	rate  float64
}

// clockPoint says that the speaker's clock was off ahead of the raw time.
type clockPoint struct {
	raw time.Duration
	off int64 // ns
}

const (
	followNeeds  = 8   // Syncs
	followPoints = 120 // seconds
	followFit    = 10  // seconds until there is a rate
	followJump   = 5 * time.Millisecond
	followLow    = 16 // Syncs
)

func (f *follower) reset() { *f = follower{master: f.master} }

// restart forgets what was measured, but not the Sync in hand.
func (f *follower) restart() { f.n, f.low, f.inSec, f.pts, f.rate = 0, 0, 0, f.pts[:0], 0 }

// offset is how far the speaker's clock is ahead at a raw time, in ns.
func (f *follower) offset(raw time.Duration) int64 {
	return f.fit.off + int64(f.rate*float64(raw-f.fit.raw))
}

func (f *follower) sync(seq uint16, fix int64, raw time.Duration) {
	f.seq, f.at, f.fix, f.open = seq, raw, fix, true
}

// followUp takes the time, in ns, at which the last Sync was sent.
func (f *follower) followUp(seq uint16, sent int64) {
	if !f.open || f.seq != seq {
		return
	}
	f.open = false
	f.add(clockPoint{f.at, sent + f.fix - int64(f.at)})
}

func (f *follower) add(p clockPoint) {
	f.last = p.raw
	if f.n > 0 {
		switch d := time.Duration(p.off - f.offset(p.raw)); {
		case d > followJump: // that can't be a delay: the clock was set
			f.restart()
		case d < -followJump:
			// A few Syncs that far off can be held up. Not so the first
			// one of a speaker that was away: it may have been restarted.
			if f.low++; f.low < followLow && !f.old {
				return
			}
			f.restart()
		default:
			f.low = 0
		}
	}
	f.old = false
	f.n++
	if f.inSec == 0 || p.off > f.best.off {
		f.best = p
	}
	f.inSec++
	if len(f.pts) == 0 && (f.n == 1 || p.off > f.fit.off) {
		f.fit = p
	}
	if f.inSec < 8 {
		return
	}
	f.inSec = 0
	if len(f.pts) == followPoints {
		f.pts = append(f.pts[:0], f.pts[1:]...)
	}
	f.pts = append(f.pts, f.best)
	f.line()
}

// line fits a line through the points.
func (f *follower) line() {
	p0 := f.pts[0]
	if len(f.pts) < followFit {
		f.fit = p0
		for _, p := range f.pts {
			if p.off > f.fit.off {
				f.fit = p
			}
		}
		return
	}
	var sx, sy, sxx, sxy float64
	for _, p := range f.pts {
		x, y := float64(p.raw-p0.raw), float64(p.off-p0.off)
		sx, sy, sxx, sxy = sx+x, sy+y, sxx+x*x, sxy+x*y
	}
	n := float64(len(f.pts))
	d := n*sxx - sx*sx
	if d <= 0 {
		return
	}
	f.rate = min(max((n*sxy-sx*sy)/d, -maxSteer), maxSteer)
	f.fit = clockPoint{p0.raw + time.Duration(sx/n), p0.off + int64(sy/n)}
}

// group is a sync.WaitGroup with the Go method of Go 1.25.
type group struct{ sync.WaitGroup }

func (g *group) Go(f func()) {
	g.Add(1)
	go func() {
		defer g.Done()
		f()
	}()
}
