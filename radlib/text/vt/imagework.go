package vt

import (
	"errors"
	"math"
	"time"
)

// Image work budget. Write runs on the front end's loop, and a few bytes
// of output can ask for a lot of work on images: decode a file or a blank
// canvas of many megapixels, copy a whole frame, scroll a thousand rows.
// Without a budget a small stream of such commands keeps Write busy for
// minutes.
//
// Work is counted in bytes, one unit being about what it takes to copy a
// byte of pixels (up to 2 ns). What is owed is paid back by the bytes
// written and by time, and no more than workBurst times the screen's image
// budget (Options.MaxImageBytes) may be owed. Past that a kitty command is
// answered with EBUSY and a sixel is not drawn.
const (
	workBurst   = 4
	workPerByte = 256       // paid back by each byte written
	workPerSec  = 256 << 20 // and by each second
	sixelWork   = 2         // for a byte of a sixel's pixels, which can be painted several times
	cellWork    = 16        // for a cell of a row scrolled
)

type imageWork struct {
	debt int64
	at   time.Time        // up to when time has paid
	now  func() time.Time // for tests; nil means time.Now
}

var errImageBusy = errors.New("EBUSY:too much image work for the data sent so far")

func (w *imageWork) time() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}

// workLimit is the most work that may be owed.
func (s *Screen) workLimit() int64 {
	return workBurst * min(int64(max(s.maxImageBytes, DefaultMaxImageBytes)), math.MaxInt64/4/workBurst)
}

// workLeft reports whether more work can be done. It is for work of which
// the size shows only when it is done: addWork then counts it, so what is
// owed goes over the limit by one image at most.
func (s *Screen) workLeft() bool { return s.gfx.work.debt < s.workLimit() }

// addWork counts work that was done.
func (s *Screen) addWork(n int64) {
	w := &s.gfx.work
	if n <= 0 {
		return
	}
	if w.debt == 0 {
		w.at = w.time()
	}
	w.debt += n
}

// chargeWork counts n of work about to be done. It reports false, and
// counts nothing, if that would owe more than the limit.
func (s *Screen) chargeWork(n int64) bool {
	if n > 0 && s.gfx.work.debt+n > s.workLimit() {
		return false
	}
	s.addWork(n)
	return true
}

// payWork pays for n bytes of input.
func (s *Screen) payWork(n int64) {
	w := &s.gfx.work
	w.debt = max(w.debt-n*workPerByte, 0)
}

// payWorkTime pays for the time since it was last called.
func (s *Screen) payWorkTime() {
	w := &s.gfx.work
	if w.debt == 0 {
		return
	}
	now := w.time()
	paid := max(now.Sub(w.at).Seconds(), 0) * workPerSec
	w.at = now
	w.debt -= int64(min(paid, float64(w.debt)))
}

// scrollWork is the work of moving the cursor down n rows: that of the
// rows it scrolls.
func (s *Screen) scrollWork(n int) int64 {
	if s.cur.y > s.bot {
		return 0
	}
	return int64(max(n-(s.bot-s.cur.y), 0)) * int64(s.cols) * cellWork
}
