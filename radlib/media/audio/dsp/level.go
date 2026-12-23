package dsp

import (
	"math"
	"sync/atomic"
)

// MaxGain is the highest gain of Gain and of a mixer input, in dB.
const MaxGain = 60

const rampMillis = 20 // how long a change of gain takes

// level is a gain that one goroutine applies while others may set it. A
// new gain is reached in a linear ramp.
type level struct {
	db   atomic.Uint64 // the gain in dB, as Float64bits
	seen uint64        // the db that to belongs to
	run  bool          // samples went through since reset; a change needs a ramp

	from, to  float64 // linear gains at the start and end of the ramp
	at, steps int     // frames of the ramp done, and in all
}

func (l *level) init(db float64, rate int) {
	l.steps = frames(rampMillis, rate, 1)
	l.set(db)
	l.reset()
}

// set may be called from any goroutine.
func (l *level) set(db float64) {
	switch {
	case db != db:
		db = 0
	case db > MaxGain:
		db = MaxGain
	}
	l.db.Store(math.Float64bits(db))
}

func (l *level) get() float64 { return math.Float64frombits(l.db.Load()) }

func (l *level) reset() {
	l.run = false
	l.look()
}

// look takes over a gain that was set.
func (l *level) look() {
	db := l.db.Load()
	if l.run && db == l.seen {
		return
	}
	to := 1.0
	if db != 0 { // 0 dB is exactly 1
		to = math.Pow(10, math.Float64frombits(db)/20)
	}
	if l.run {
		l.from, l.at = l.now(), 0
	} else {
		l.at = l.steps
	}
	l.to, l.seen = to, db
}

// now returns the gain of the next frame.
func (l *level) now() float64 {
	if l.at == l.steps {
		return l.to
	}
	return l.from + (l.to-l.from)*float64(l.at)/float64(l.steps)
}

// silent says that nothing is heard at this gain.
func (l *level) silent() bool { return l.at == l.steps && l.to == 0 }

// apply multiplies whole frames of ch channels by the gain.
func (l *level) apply(s []float32, ch int) {
	if len(s) == 0 {
		return
	}
	l.look()
	l.run = true
	for l.at < l.steps && len(s) > 0 {
		g := float32(l.now())
		for i := range s[:ch] {
			s[i] *= g
		}
		s = s[ch:]
		l.at++
	}
	switch g := float32(l.to); g {
	case 1:
	case 0:
		clear(s)
	default:
		for i := range s {
			s[i] *= g
		}
	}
}
