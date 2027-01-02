//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"errors"
	"image"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/render"
)

func grow(s *surface, n int64) { s.card.Device.(*testCard).big.Store(n) }

// lost has a card fail that isn't the only one: kill can't tell them apart.
func lost(d device.Device) {
	err := errors.New("the card is lost")
	d.(*testCard).lost.Store(&err)
}

// poll does what a window does between frames until ok, and reports whether
// that came in time.
func (f *fixture) poll(ok func() bool, long time.Duration, ss ...*surface) bool {
	f.t.Helper()
	for end := time.Now().Add(long); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
		for _, s := range ss {
			if err := s.Err(); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	return true
}

// oneCard waits until only one card is open: a driver closes the others in
// the background.
func oneCard(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); testCards.Load() != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d cards are open", testCards.Load())
		}
	}
}

// inFrame is the pixels of a window's content as the app drew them.
type inFrame struct {
	s        *surface
	c        *testChain
	size     image.Point
	at       image.Rectangle
	want, bd *gfx.Surface
	r        *rand.Rand
}

func newInFrame(f *fixture, size image.Point, at image.Rectangle, seed uint64) *inFrame {
	x := &inFrame{s: f.window(render.WindowOptions{Decorated: true}), size: size, at: at, bd: pattern(size.X, size.Y, seed), r: rand.New(rand.NewPCG(seed, 5))}
	x.c = f.last()
	x.want = gfx.NewSurface(at.Dx(), at.Dy())
	c := begin(f.t, x.s, size, at)
	c.Clear(gfx.RGB(10, 20, 30))
	x.want.Clear(gfx.RGB(10, 20, 30))
	draw(x.r, at.Size(), 12, c, x.want)
	end(f.t, x.s, nil, x.bd)
	return x
}

// more draws a small change and compares all that is shown.
func (x *inFrame) more(t *testing.T, what string) {
	t.Helper()
	c := begin(t, x.s, x.size, x.at)
	if !c.Kept() {
		t.Errorf("%s: the canvas has lost its pixels", what)
	}
	end(t, x.s, draw(x.r, image.Pt(20, 20), 1, c, x.want), nil)
	same(t, what, x.c.read(), composed(x.size, x.at, x.want, x.bd))
}

// When a driver keeps much memory for the frames so far, the windows go on
// with a new card once they rest. The app isn't asked for anything, and sees
// nothing of it.
func TestRenewAtRest(t *testing.T) {
	f := newFixture(t, 2)
	x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
	y := newInFrame(f, image.Pt(40, 90), image.Rect(3, 3, 37, 87), 2)
	empty := f.window(render.WindowOptions{}) // has no frame yet
	defer func() { x.s.Close(); y.s.Close(); empty.Close() }()
	old := x.s.card
	grow(x.s, renewAt-1)
	if f.poll(func() bool { return x.s.display.renewal.running() }, 2*restPause, x.s, y.s, empty) {
		t.Fatal("a new card for so little")
	}
	grow(x.s, renewAt)
	x.more(t, "before")
	y.more(t, "before")
	if !f.poll(func() bool { return x.s.card != old }, 30*time.Second, x.s, y.s, empty) {
		t.Fatal("no new card")
	}
	if y.s.card != x.s.card || empty.card != x.s.card || f.d.engine != x.s.engine {
		t.Error("not all windows have the new card")
	}
	if x.c.renewed != 1 || y.c.renewed != 1 || x.c.closed+y.c.closed > 0 {
		t.Error("the windows' chains")
	}
	oneCard(t)
	for range 3 {
		x.more(t, "after")
		y.more(t, "after")
	}
	begin(t, empty, image.Pt(8, 8), image.Rect(0, 0, 8, 8)).Clear(gfx.RGB(1, 2, 3))
	end(t, empty, nil, nil)
	if n := f.d.opens(); n != 1 {
		t.Errorf("it counts as %d openings", n)
	}
	f.d.cards.mu.Lock()
	if n := x.s.card.users; n != 1 {
		t.Errorf("%d users", n)
	}
	f.d.cards.mu.Unlock()
}

// A window that draws all the time isn't interrupted, unless the driver has
// very much.
func TestRenewWhileDrawing(t *testing.T) {
	f := newFixture(t, 2)
	x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
	defer x.s.Close()
	old := x.s.card
	grow(x.s, renewAnyway-1)
	for end := time.Now().Add(2 * restPause); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		x.more(t, "drawing")
		f.poll(func() bool { return false }, 0, x.s)
	}
	if x.s.card != old || f.d.renewal.running() {
		t.Fatal("a new card while the window draws")
	}
	grow(x.s, renewAnyway)
	for end := time.Now().Add(30 * time.Second); x.s.card == old; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no new card")
		}
		x.more(t, "waiting")
	}
	x.more(t, "after")
}

// Without a new card the old one stays, and it isn't tried again at once.
func TestRenewFails(t *testing.T) {
	f := newFixture(t, 2)
	x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
	defer x.s.Close()
	good, tries := openCard, 0
	openCard = func(uint64) (device.Device, error) { tries++; return nil, errors.New("no more cards") }
	defer func() { openCard = good }()
	old := x.s.card
	grow(x.s, renewAt)
	x.more(t, "before")
	if !f.poll(func() bool { return !f.d.renewal.after.IsZero() }, 30*time.Second, x.s) {
		t.Fatal("it wasn't tried")
	}
	x.more(t, "after")
	f.poll(func() bool { return false }, 2*restPause, x.s)
	if x.s.card != old || tries != 1 || f.d.renewal.running() || f.d.opens() != 1 {
		t.Errorf("%d tries, opened %d times", tries, f.d.opens())
	}
	x.more(t, "later")

	// The new card is lost while the windows move there.
	openCard = func(n uint64) (device.Device, error) {
		d, err := good(n)
		if err == nil {
			lost(d)
		}
		return d, err
	}
	f.d.renewal.after, f.d.renewal.timed = time.Time{}, false
	x.more(t, "again")
	if !f.poll(func() bool { return !f.d.renewal.after.IsZero() }, 30*time.Second, x.s) {
		t.Fatal("it wasn't tried again")
	}
	if x.s.card != old || x.c.renewed != 0 {
		t.Error("it changed to a lost card")
	}
	x.more(t, "after the second")
}

// The old card is lost, or the display closed, while the new one is opened.
func TestRenewTooLate(t *testing.T) {
	for _, what := range []string{"lost", "closed"} {
		t.Run(what, func(t *testing.T) {
			f := newFixture(t, 2)
			x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
			good, begun, on := openCard, make(chan struct{}), make(chan struct{})
			openCard = func(n uint64) (device.Device, error) { close(begun); <-on; return good(n) }
			defer func() { openCard = good }()
			old := x.s.card
			grow(x.s, renewAt)
			x.more(t, "before")
			if !f.poll(func() bool { return f.d.renewal.running() }, 30*time.Second, x.s) {
				t.Fatal("no new card is opened")
			}
			<-begun
			if what == "closed" {
				x.s.Close()
				f.d.Close()
				close(on)
				gone(t)
				return
			}
			lost(old.Device)
			x.s.Close()
			if w, err := f.newWindow(render.WindowOptions{}); w != nil || err != nil {
				t.Fatalf("NewWindow = %v, %v", w, err)
			}
			close(on)
			y := newInFrame(f, x.size, x.at, 3) // which waits
			y.more(t, "after")
			if f.d.renewal.running() {
				t.Error("the renewal goes on")
			}
			oneCard(t) // the lost one is closed in the background
			y.s.Close()
		})
	}
}

// A caret that blinks in a window doesn't keep it from resting.
func TestRenewCaret(t *testing.T) {
	f := newFixture(t, 2)
	x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
	defer x.s.Close()
	old := x.s.card
	grow(x.s, renewAt)
	for end := time.Now().Add(30 * time.Second); x.s.card == old; {
		if time.Now().After(end) {
			t.Fatal("no new card")
		}
		x.more(t, "blinking")
		f.poll(func() bool { return x.s.card != old }, 530*time.Millisecond, x.s)
	}
	x.more(t, "after")
}

// A new card that no moment is found for doesn't stay open beside the old one.
func TestRenewNoMoment(t *testing.T) {
	defer func(d time.Duration) { renewWait = d }(renewWait)
	renewWait = 500 * time.Millisecond
	f := newFixture(t, 2)
	x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
	defer x.s.Close()
	old := x.s.card
	grow(x.s, renewAt)
	x.more(t, "before")
	if !f.poll(func() bool { return f.d.renewal.running() }, 30*time.Second, x.s) {
		t.Fatal("no new card is opened")
	}
	draw := func(ok func() bool, what string) {
		t.Helper()
		for end := time.Now().Add(30 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
			x.more(t, "drawing")
			f.poll(func() bool { return false }, 0, x.s)
		}
	}
	draw(func() bool { return f.d.renewal.card != nil }, "the new card isn't there")
	draw(func() bool { return !f.d.renewal.running() }, "the new card waits on")
	draw(func() bool { return testCards.Load() == 1 }, "the new card is still open")
	if f.poll(func() bool { return x.s.card != old || f.d.renewal.running() }, 2*renewRest, x.s) {
		t.Error("it is tried again at once")
	}
	f.d.renewal.after, f.d.renewal.timed = time.Time{}, false
	x.more(t, "later")
	if !f.poll(func() bool { return x.s.card != old }, 30*time.Second, x.s) {
		t.Fatal("no new card later")
	}
	x.more(t, "after")
}

// The display finds out about its new card before a frame that then doesn't
// come.
func TestRenewSeenByReady(t *testing.T) {
	f := newFixture(t, 2)
	x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
	defer x.s.Close()
	old := x.s.card
	grow(x.s, renewAt)
	x.more(t, "before")
	if !f.poll(func() bool { return f.d.renewal.running() }, 30*time.Second, x.s) {
		t.Fatal("no new card is opened")
	}
	for end := time.Now().Add(30 * time.Second); f.d.renewal.card == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the new card isn't there")
		}
		f.d.renew(false)
	}
	if !f.poll(func() bool { return x.s.card != old }, 10*time.Second, x.s) {
		t.Fatal("both cards stay open")
	}
}

// A display that couldn't change tries again later without a frame. The new
// card that it gave back doesn't make others forget the old one.
func TestRenewAgain(t *testing.T) {
	f := newFixture(t, 2)
	x := newInFrame(f, image.Pt(64, 50), image.Rect(6, 11, 56, 44), 1)
	defer x.s.Close()
	old := x.s.card
	grow(x.s, renewAt)
	x.more(t, "before")
	if !f.poll(func() bool { return f.d.renewal.running() }, 30*time.Second, x.s) {
		t.Fatal("no new card is opened")
	}
	for end := time.Now().Add(30 * time.Second); f.d.renewal.card == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the new card isn't there")
		}
		f.d.renew(false)
	}
	f.d.renewal.drop(f.d)
	f.d.renewal.after = time.Now().Add(2 * time.Second)
	for end := time.Now().Add(10 * time.Second); testCards.Load() != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the new card is still open")
		}
	}
	if s := f.slot(); s.card != old || s.opens != 1 {
		t.Errorf("the slot has %p, not %p, opened %d times", s.card, old, s.opens)
	}
	f.d.renewal.due.Store(true) // another display has changed
	if f.poll(func() bool { return x.s.card != old }, time.Second, x.s) {
		t.Error("it didn't wait")
	}
	if !f.poll(func() bool { return x.s.card != old }, 30*time.Second, x.s) {
		t.Fatal("it didn't try again")
	}
	if s := f.slot(); s.card != x.s.card {
		t.Error("the slot has another card")
	}
}

// Displays that share a card also share the new one.
func TestRenewShared(t *testing.T) {
	f := newFixture(t, 2)
	g := f.another()
	size, at := image.Pt(64, 50), image.Rect(6, 11, 56, 44)
	x, y := newInFrame(f, size, at, 1), newInFrame(g, size, at, 2)
	old := x.s.card
	grow(x.s, renewAt)
	x.more(t, "before")
	if !f.poll(func() bool { return x.s.card != old }, 30*time.Second, x.s) {
		t.Fatal("no new card")
	}
	// Its windows rest, and nothing wakes it but this.
	if !g.d.renewal.due.Load() {
		t.Error("the other display isn't told")
	}
	if !g.poll(func() bool { return y.s.card != old }, 30*time.Second, y.s) {
		t.Fatal("no new card for the other display")
	}
	if x.s.card != y.s.card {
		t.Error("two new cards")
	}
	oneCard(t)
	x.more(t, "after")
	y.more(t, "after")
	x.s.Close()
	y.s.Close()
	g.d.Close()
}

// Each card that a slot has had goes out of it when it is closed, in whatever
// order that happens.
func TestRenewSlot(t *testing.T) {
	for _, order := range [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		c := newCards()
		s := &slot{opens: 1}
		var all []*openedCard
		for range 3 {
			s.card = &openedCard{Device: noCard{}, cards: c, slot: s, users: 1, former: s.card}
			all = append(all, s.card)
		}
		left := map[*openedCard]bool{all[0]: true, all[1]: true, all[2]: true}
		for _, i := range order {
			all[i].drop()
			delete(left, all[i])
			n := 0
			for o := s.card; o != nil; o = o.former {
				if n++; !left[o] {
					t.Errorf("%v: card %d closed, and a closed one is in the slot", order, i)
				}
			}
			if n != len(left) || (s.opens == 0) != (n == 0) {
				t.Errorf("%v: card %d closed: %d of %d in the slot, opened %d times", order, i, n, len(left), s.opens)
			}
		}
	}
}

// noCard is a card that is only closed.
type noCard struct{ device.Device }

func (noCard) Err() error { return nil }
func (noCard) Close()     {}
