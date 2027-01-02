package vt

import (
	"errors"
	"math"
	"path/filepath"
	"sync/atomic"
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

// Files are read on a goroutine of their own, because the file system may
// never answer: a path in a network mount whose server is gone holds
// whoever looks at it, also in calls that take no time limit (#495).
const (
	maxLateReads = 2              // reads without an answer yet; more are refused at once
	waitWork     = 4 * workPerSec // for a second of waiting past freeWait: at most a quarter of the time is spent waiting
)

// freeWait is how long a file is waited for before that counts as work. A
// variable for tests.
var freeWait = 100 * time.Millisecond

// fileWait is how long a file is waited for. A variable for tests.
var fileWait = time.Second

// resolveMedium is the first to look at a path. A variable for tests.
var resolveMedium = filepath.EvalSymlinks

// fileReads counts the goroutines that are still at a file.
type fileReads struct{ late *atomic.Int32 }

func (r *fileReads) counter() *atomic.Int32 {
	if r.late == nil {
		r.late = new(atomic.Int32)
	}
	return r.late
}

// inTime runs f, which works with files, on a goroutine of its own, and
// reports whether it came back in time. If not, or if too many before it
// have not come back either, the caller must not look at what f sets. If
// Write waits for it (holds), waiting is work.
func (l *kittyLoader) inTime(f func()) bool {
	late := l.reads // not l, which would stay for as long as f takes
	if late.Load() >= maxLateReads {
		return false
	}
	late.Add(1)
	start := time.Now()
	done := make(chan struct{})
	go func() {
		f()
		late.Add(-1)
		close(done)
	}()
	limit := time.NewTimer(fileWait)
	defer limit.Stop()
	ok := false
	select {
	case <-done:
		ok = true
	case <-limit.C:
	}
	if l.holds {
		l.c.work += int64(max(time.Since(start)-freeWait, 0).Seconds() * waitWork)
	}
	return ok
}

// readMedium is readMedium with a time limit, for it and for consume.
func (l *kittyLoader) readMedium(name string, limit int64) ([]byte, func(used int) bool, error) {
	type result struct {
		data    []byte
		consume func(int) bool
		err     error
	}
	r, cmd := new(result), l.c // the read may outlast this call
	if !l.inTime(func() { r.data, r.consume, r.err = readMedium(&cmd, name, limit) }) {
		return nil, nil, errMedium
	}
	if r.err != nil {
		return nil, nil, r.err
	}
	return r.data, func(used int) bool {
		removed := new(bool)
		return l.inTime(func() { *removed = r.consume(used) }) && *removed
	}, nil
}

// workCount counts work that is done beside the screen, which adds it to
// what is owed afterwards.
type workCount struct {
	done, left int64
}

// workCount returns one that has all the work left that the screen has.
func (s *Screen) workCount() workCount { return workCount{left: s.workLimit() - s.gfx.work.debt} }

func (w *workCount) add(n int64) { w.done += n }

// charge is Screen.chargeWork.
func (w *workCount) charge(n int64) bool {
	if n > 0 && w.done+n > w.left {
		return false
	}
	w.done += n
	return true
}
