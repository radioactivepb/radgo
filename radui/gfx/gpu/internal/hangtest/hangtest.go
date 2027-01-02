// Package hangtest has a test draw again when Metal says that the card hung.
// The virtual cards of GitHub's Macs do that now and then under load, and
// apps get past it with a new renderer. Only that report counts: any other
// error, and a scene that hangs twice, fail as ever, so a shader that never
// ends still shows.
//
// A test that draws begins with
//
//	defer hangtest.Scene(t, func() { TestName(t) })()
//
// and its helpers call Check with an error of drawing before they fail.
package hangtest

import (
	"strings"
	"sync"
	"testing"
)

// hung is in the text of the one error of Metal's that counts.
const hung = "kIOGPUCommandBufferCallbackErrorHang"

// redraws is how many scenes a test program draws again.
const redraws = 2

// scene is what is known of a test that can be drawn again.
type scene struct {
	drawing bool // in a run that Check may stop
	again   bool // it has been drawn again
	before  []func()
}

var (
	mu     sync.Mutex
	scenes = map[testing.TB]*scene{}
	left   = redraws
)

// stop is what Check panics with to end a run.
type stop struct{ err error }

// Scene notes that t can be drawn again, by calling again. The function it
// returns is to be deferred, before everything that the run defers itself.
func Scene(t testing.TB, again func()) (done func()) {
	mu.Lock()
	s := scenes[t]
	if s == nil {
		s = &scene{}
		scenes[t] = s
		t.Cleanup(func() {
			mu.Lock()
			defer mu.Unlock()
			delete(scenes, t)
		})
	}
	s.drawing = true
	mu.Unlock()
	return func() {
		t.Helper()
		p := recover() // only works here, in the deferred function itself
		mu.Lock()
		s.drawing = false
		before := s.before
		s.before = nil
		mu.Unlock()
		if p == nil {
			return
		}
		h, ok := p.(stop)
		if !ok {
			panic(p)
		}
		t.Logf("Metal says that the card hung (%v): drawing again with a new renderer", h.err)
		for i := len(before) - 1; i >= 0; i-- {
			before[i]()
		}
		again()
	}
}

// Check ends the run of t's scene if err is Metal's report of a hung card
// and the scene can be drawn again. Otherwise it returns, and the caller
// deals with err as with any other. Call it on the test's goroutine.
func Check(t testing.TB, err error) {
	if err == nil || !strings.Contains(err.Error(), hung) {
		return
	}
	mu.Lock()
	s := scenes[t]
	ok := s != nil && s.drawing && !s.again && left > 0
	if ok {
		s.again = true
		left--
	}
	mu.Unlock()
	if ok {
		panic(stop{err})
	}
}

// Before has f run before the scene of t is drawn again, to close what the
// run that ends has open.
func Before(t testing.TB, f func()) {
	mu.Lock()
	defer mu.Unlock()
	if s := scenes[t]; s != nil {
		s.before = append(s.before, f)
	}
}

// Redrawn reports whether t's scene has been drawn again. What the first run
// left is then open until the test ends.
func Redrawn(t testing.TB) bool {
	mu.Lock()
	defer mu.Unlock()
	s := scenes[t]
	return s != nil && s.again
}
