package vt

import (
	"bytes"
	"sync"
	"time"
)

// Pictures are decoded beside Write if the front end can go on later
// (Options.OnResume): a large one takes a third of a second, and a front
// end that writes on its window's goroutine draws nothing until then
// (#449). The output waits, not Write: what comes after the picture is kept
// as it was written, and Resume goes on with it. So the program's answers
// and all it does with the picture stay in order without more ado, and one
// screen decodes one picture at a time.

// quickWait is how long one Write or Resume waits for all the pictures in
// it before it leaves one to Resume. Most small ones are ready by then. A
// variable for tests.
var quickWait = 2 * time.Millisecond

// maxKept bounds what is kept while a picture is decoded, besides one Write.
// Past it Write waits for the picture. A variable for tests.
var maxKept = 8 << 20

// pictureWait is what the screen waits for.
type pictureWait struct {
	onResume func()
	job      *pictureJob // nil when nothing is waited for
	kept     []keptOutput
	bytes    int
	quick    time.Duration // left of quickWait
	refuse   bool          // no picture may be waited for: see CancelWait
}

// keptOutput is what one Write brought, or what is left of it.
type keptOutput struct {
	b    []byte
	paid bool // payWork has counted it
}

// pictureJob is a picture that is being decoded on another goroutine.
type pictureJob struct {
	then func(ok bool) // goes on with it, on the screen's goroutine
	done chan struct{}

	mu       sync.Mutex
	finished bool
	left     bool // to Resume, which onResume asks for
}

// besides runs work, which must not touch the screen, and then then, with ok
// true. Without OnResume that is all. With it, work runs on a goroutine of
// its own, and if it takes long Write returns and Resume runs then. ok is
// false for a picture that nobody waits for any more: see CancelWait. work
// may still be running then.
func (s *Screen) besides(work func(), then func(ok bool)) {
	w := &s.wait
	switch {
	case w.refuse:
		then(false)
		return
	case w.onResume == nil:
		work()
		then(true)
		return
	}
	j := &pictureJob{then: then, done: make(chan struct{})}
	resume := w.onResume
	go func() {
		work()
		j.mu.Lock()
		j.finished = true
		left := j.left
		j.mu.Unlock()
		close(j.done)
		if left {
			resume()
		}
	}()
	if w.quick > 0 {
		start := time.Now()
		t := time.NewTimer(w.quick)
		select {
		case <-j.done:
		case <-t.C:
		}
		t.Stop()
		w.quick -= time.Since(start)
	}
	j.mu.Lock()
	j.left = !j.finished
	j.mu.Unlock()
	if !j.left {
		then(true)
		return
	}
	w.job = j
	// The strings may be what work reads.
	s.parser.str, s.parser.osc, s.parser.stop = nil, nil, true
}

// Waiting reports whether the screen waits for a picture that is being
// decoded (Options.OnResume). It keeps what is written meanwhile, for
// Resume. A front end can as well leave the output in the pty, or in a
// buffer of its own: more than 8 MiB is not kept, and Write then waits for
// the picture.
//
// Experimental: new in 0.7.
func (s *Screen) Waiting() bool { return s.wait.job != nil }

// Resume shows the picture the screen has waited for and goes on with the
// output that came after it. Call it after OnResume, on the goroutine that
// owns the Screen, and then look at all that is looked at after a Write:
// notifications, events, the bell and so on. The output can hold another
// picture that takes long: then the screen waits again (Waiting) and
// OnResume comes once more. Resume does nothing while the picture is not
// ready, and when the screen does not wait.
//
// Experimental: new in 0.7.
func (s *Screen) Resume() {
	j := s.wait.job
	if j == nil {
		return
	}
	select {
	case <-j.done:
		s.resume(true)
	default:
	}
}

// CancelWait gives up the picture that the screen waits for, as if it had
// been refused, and goes on with the output that came after it. Other
// pictures in that output are refused too, so the screen does not wait
// afterwards. It is for a user who does not want to wait, as when they reset
// the terminal.
//
// Experimental: new in 0.7.
func (s *Screen) CancelWait() {
	if s.wait.job == nil {
		return
	}
	s.wait.refuse = true
	s.resume(false)
	s.wait.refuse = false
}

// resume goes on after the picture waited for, up to the next one.
func (s *Screen) resume(ok bool) {
	w := &s.wait
	then := w.job.then
	w.job = nil
	w.quick = quickWait
	s.payWorkTime()
	first := func() {
		s.parser.unknown = false
		then(ok)
		s.parser.traceResumed(ok)
	}
	for w.job == nil && (first != nil || len(w.kept) > 0) {
		var k keptOutput
		if len(w.kept) > 0 {
			k, w.kept[0] = w.kept[0], k
			w.kept = w.kept[1:]
			w.bytes -= len(k.b)
		}
		s.write(k, first)
		first = nil
	}
	if len(w.kept) == 0 {
		w.kept = nil
	}
}

// keep keeps p, which came while the screen waits. It waits for the picture
// itself when that would be too much, and reports false if the screen does
// not wait any more then.
func (s *Screen) keep(p []byte) bool {
	w := &s.wait
	for w.job != nil {
		if w.bytes+len(p) <= maxKept {
			w.kept = append(w.kept, keptOutput{b: bytes.Clone(p)})
			w.bytes += len(p)
			return true
		}
		<-w.job.done
		s.resume(true)
	}
	return false
}

// keepRest keeps what a Write could not get to, before all else that is kept.
func (s *Screen) keepRest(p []byte) {
	w := &s.wait
	w.kept = append([]keptOutput{{b: bytes.Clone(p), paid: true}}, w.kept...)
	w.bytes += len(p)
}
