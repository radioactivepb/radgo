package window

import (
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// fakeWS stands in for a window system on the UI thread: msgs are its
// messages, "enter" starts a nested modal loop (as DispatchMessage does
// during a window drag) that runs until "exit", and "tick" is the modal
// loop's timer, which yields to the app when it has events or its wait
// is up. Every other
// message is an event for the app.
type fakeWS struct {
	t    *uiThread
	msgs chan string

	// Shared between the UI thread and the app; the hand-off orders it.
	queue []string
	modal int
	draws []int // the modal depth at each draw
}

func newFakeWS() *fakeWS {
	f := &fakeWS{t: newUIThread(), msgs: make(chan string, 64)}
	f.t.pump = f.pump
	return f
}

func (f *fakeWS) pump() error {
	for !f.t.quit {
		now := time.Now()
		if len(f.queue) > 0 || f.t.wait.expired(now) {
			return nil
		}
		var timer <-chan time.Time
		if d := f.t.wait.left(now); d >= 0 {
			timer = time.After(d)
		}
		select {
		case m := <-f.msgs:
			f.dispatch(m)
		case <-timer:
		}
	}
	return nil
}

func (f *fakeWS) dispatch(m string) {
	switch m {
	case "enter":
		f.modal++
		depth := f.modal
		for f.modal >= depth && !f.t.quit {
			f.dispatch(<-f.msgs)
		}
	case "exit":
		f.modal--
	case "tick":
		if f.modal > 0 && (len(f.queue) > 0 || f.t.wait.expired(time.Now())) {
			f.t.yield()
		}
	default:
		f.queue = append(f.queue, m)
	}
}

// take is the app's side of Poll: wait, then take the queued events.
func (f *fakeWS) take(timeout time.Duration) []string {
	if err := f.t.waitEvents(timeout); err != nil {
		panic(err)
	}
	evs := f.queue
	f.queue = nil
	return evs
}

func (f *fakeWS) draw() { f.t.call(func() { f.draws = append(f.draws, f.modal) }) }

func TestUIThreadDrawsDuringModalLoop(t *testing.T) {
	f := newFakeWS()
	in := []string{"key1", "enter", "size1", "tick", "size2", "tick", "tick", "exit", "key2"}
	for _, m := range in {
		f.msgs <- m
	}
	var seen []string
	deadline := time.Now().Add(10 * time.Second)
	for len(seen) < 4 {
		if time.Now().After(deadline) {
			t.Fatalf("timed out; seen %v", seen)
		}
		seen = append(seen, f.take(time.Second)...)
		f.draw()
	}
	if want := []string{"key1", "size1", "size2", "key2"}; !slices.Equal(seen, want) {
		t.Errorf("events %v, want %v", seen, want)
	}
	inModal := 0
	for _, d := range f.draws {
		if d > 0 {
			inModal++
		}
	}
	if inModal < 2 {
		t.Errorf("draws at modal depths %v: want at least two inside the modal loop", f.draws)
	}
	f.t.stop(func() {})
}

func TestUIThreadWaitTimeout(t *testing.T) {
	f := newFakeWS()
	start := time.Now()
	if evs := f.take(30 * time.Millisecond); len(evs) != 0 {
		t.Errorf("events %v from an idle window system", evs)
	}
	if d := time.Since(start); d < 30*time.Millisecond {
		t.Errorf("wait returned after %v, before its timeout", d)
	}
	if evs := f.take(0); len(evs) != 0 {
		t.Errorf("events %v from a zero wait", evs)
	}
	f.t.stop(func() {})
}

// Inside a modal loop with no events for the app, the app's wait ends
// at its timeout (on the next timer tick), not earlier and not at the
// end of the loop.
func TestUIThreadModalTimeout(t *testing.T) {
	f := newFakeWS()
	f.msgs <- "enter"
	stop := make(chan struct{})
	ticked := make(chan struct{})
	go func() {
		defer close(ticked)
		for {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				f.msgs <- "tick"
			}
		}
	}()
	start := time.Now()
	if evs := f.take(30 * time.Millisecond); len(evs) != 0 {
		t.Errorf("events %v", evs)
	}
	if d := time.Since(start); d < 30*time.Millisecond {
		t.Errorf("wait returned after %v, before its timeout", d)
	}
	f.draw()
	close(stop)
	<-ticked
	f.msgs <- "exit"
	f.msgs <- "key"
	if evs := f.take(5 * time.Second); !slices.Equal(evs, []string{"key"}) {
		t.Errorf("events %v, want [key]", evs)
	}
	if !slices.Equal(f.draws, []int{1}) {
		t.Errorf("draws at modal depths %v, want [1]", f.draws)
	}
	f.t.stop(func() {})
}

// The app stops (App.Close) while the UI thread is inside a modal loop.
func TestUIThreadStopInsideModalLoop(t *testing.T) {
	f := newFakeWS()
	f.msgs <- "enter"
	f.msgs <- "size"
	f.msgs <- "tick"
	if evs := f.take(5 * time.Second); !slices.Equal(evs, []string{"size"}) {
		t.Fatalf("events %v, want [size]", evs)
	}
	var depth int
	f.t.stop(func() { depth = f.modal })
	if depth != 1 {
		t.Errorf("stop ran at modal depth %d, want 1", depth)
	}
	f.t.call(func() { t.Error("call ran after stop") })
	if err := f.t.waitEvents(-1); err != nil {
		t.Errorf("wait after stop: %v", err)
	}
}

func TestUIThreadCallPanics(t *testing.T) {
	f := newFakeWS()
	defer f.t.stop(func() {})
	defer func() {
		if v := recover(); v == nil || !strings.Contains(v.(string), "boom") {
			t.Errorf("recovered %v, want the UI thread's panic", v)
		}
	}()
	f.t.call(func() { panic("boom") })
}

func TestUIWait(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		w       uiWait
		expired bool
		left    time.Duration
	}{
		{uiWait{timeout: -1}, false, -1},
		{uiWait{timeout: 0}, true, 0},
		{uiWait{timeout: time.Second, deadline: now.Add(time.Second)}, false, time.Second},
		{uiWait{timeout: time.Second, deadline: now}, true, 0},
		{uiWait{timeout: time.Second, deadline: now.Add(-time.Second)}, true, 0},
	} {
		if got := c.w.expired(now); got != c.expired {
			t.Errorf("%+v.expired = %v", c.w, got)
		}
		if got := c.w.left(now); got != c.left {
			t.Errorf("%+v.left = %v, want %v", c.w, got, c.left)
		}
	}
}

func TestUncovered(t *testing.T) {
	for _, c := range []struct {
		fw, fh, cw, ch int
		want           [][4]int
	}{
		{100, 50, 100, 50, nil},
		{100, 50, 80, 40, nil}, // the window shrank: the frame covers it
		{100, 50, 120, 50, [][4]int{{100, 0, 120, 50}}},
		{100, 50, 100, 70, [][4]int{{0, 50, 100, 70}}},
		{100, 50, 120, 70, [][4]int{{100, 0, 120, 70}, {0, 50, 100, 70}}},
		{100, 50, 90, 70, [][4]int{{0, 50, 90, 70}}}, // narrower but taller
		{100, 50, 0, 0, nil},
	} {
		got := uncovered(c.fw, c.fh, c.cw, c.ch)
		if !slices.Equal(got, c.want) {
			t.Errorf("uncovered(%d, %d, %d, %d) = %v, want %v", c.fw, c.fh, c.cw, c.ch, got, c.want)
		}
	}
}

func TestEdgeColor(t *testing.T) {
	s := gfx.NewSurface(3, 2)
	s.Clear(gfx.RGB(0x10, 0x20, 0x30)) // COLORREF 0x00BBGGRR
	if got, want := edgeColor(s), uint32(0x302010); got != want {
		t.Errorf("edgeColor = %#06x, want %#06x", got, want)
	}
	if got := edgeColor(gfx.NewSurface(0, 0)); got != 0 {
		t.Errorf("edgeColor(empty) = %#x", got)
	}
	if got := edgeColor(nil); got != 0 {
		t.Errorf("edgeColor(nil) = %#x", got)
	}
	freed := gfx.NewSurface(2, 2)
	freed.Pix = nil // as freeDIB leaves it, if W and H were not cleared
	if got := edgeColor(freed); got != 0 {
		t.Errorf("edgeColor(no pixels) = %#x", got)
	}
}

// A UI thread whose teardown ran is unlocked before its goroutine ends,
// so the runtime never has to terminate a locked thread (#85); one whose
// teardown panicked stays locked and ends with its goroutine.
func TestUIThreadStopClean(t *testing.T) {
	f := newFakeWS()
	f.t.stop(func() {})
	if !f.t.clean {
		t.Error("clean not set after a teardown that returned")
	}

	g := newFakeWS()
	func() {
		defer func() {
			if v := recover(); v != "teardown" {
				t.Errorf("recovered %v, want the teardown's panic", v)
			}
		}()
		g.t.stop(func() { panic("teardown") })
	}()
	if g.t.clean {
		t.Error("clean set after a teardown that panicked")
	}
	if !g.t.stopped {
		t.Error("not stopped after a teardown that panicked")
	}
}
