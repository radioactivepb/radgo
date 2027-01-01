//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// another returns a fixture for another connection of the same Renderer.
func (f *fixture) another() *fixture {
	g := &fixture{t: f.t, sc: &testScreen{t: f.t, ring: f.sc.ring}, woken: make(chan struct{}, 16)}
	g.d = &display{cards: f.d.cards, cacheBytes: f.d.cacheBytes, show: g.sc, wake: func() {
		select {
		case g.woken <- struct{}{}:
		default:
		}
	}}
	return g
}

// The displays of a Renderer, one for each window.App, share the card. It
// closes with the last one.
func TestDisplaysShareCard(t *testing.T) {
	a := newFixture(t, 1)
	b, c, d := a.another(), a.another(), a.another()
	// All ask while it is being opened, and one of them gives up.
	for _, f := range []*fixture{a, b, c} {
		if w, err := f.newWindow(render.WindowOptions{}); w != nil || err != nil {
			t.Fatalf("NewWindow = %v, %v", w, err)
		}
	}
	c.d.Close()
	x, y := a.window(render.WindowOptions{}), b.window(render.WindowOptions{})
	z := d.window(render.WindowOptions{}) // comes later
	if x.card != y.card || x.card != z.card || x.painter == y.painter || testCards.Load() != 1 || a.d.opens() != 1 {
		t.Fatalf("%d cards, opened %d times", testCards.Load(), a.d.opens())
	}
	card := x.card
	a.d.cards.mu.Lock()
	if card.users != 3 {
		t.Errorf("%d users", card.users)
	}
	a.d.cards.mu.Unlock()
	x.Close()
	a.d.Close()
	y.Close()
	b.d.Close()
	if err := card.Err(); err != nil {
		t.Error(err)
	}
	begin(t, z, image.Pt(8, 8), image.Rect(0, 0, 8, 8)).Clear(gfx.RGB(1, 2, 3))
	end(t, z, nil, nil)
	z.Close()
	d.d.Close()
	gone(t)
	a.d.cards.mu.Lock()
	if x := a.d.cards.slots[1]; x.card != nil || x.opens != 0 {
		t.Errorf("slot %+v", x)
	}
	a.d.cards.mu.Unlock()

	// Later on it is opened again.
	g := a.another()
	g.window(render.WindowOptions{}).Close()
	g.d.Close()
	gone(t)
}

// A lost card is opened once for all displays, and too many losses count
// for all. Those that were refused then get it back later.
func TestDisplaysLoseCard(t *testing.T) {
	a := newFixture(t, 1)
	b := a.another()
	for i := range reopenings + 1 {
		x, y := a.window(render.WindowOptions{}), b.window(render.WindowOptions{})
		if x.card != y.card || a.d.opens() != i+1 {
			t.Fatalf("opened %d times, want %d", a.d.opens(), i+1)
		}
		kill(t, x.card.Device)
		x.Close()
		y.Close()
	}
	c := a.another()
	for _, f := range []*fixture{a, b, c} {
		if _, err := f.newWindow(render.WindowOptions{}); err == nil || errors.Is(err, render.ErrUnsupported) || !strings.Contains(err.Error(), "lost too often") {
			t.Errorf("NewWindow: %v", err)
		}
	}
	// After a good while it may be tried again.
	a.d.cards.mu.Lock()
	a.d.cards.slots[1].opened = time.Now().Add(-2 * goodWhile)
	a.d.cards.mu.Unlock()
	for _, f := range []*fixture{a, b, c, a.another()} {
		f.window(render.WindowOptions{}).Close()
		f.d.Close()
	}
}

// The displays whose windows are at rest are woken when the card is lost, and
// only they.
func TestDisplaysLostAtRest(t *testing.T) {
	a := newFixture(t, 1)
	b, gone := a.another(), a.another()
	x, y := a.window(render.WindowOptions{}), b.window(render.WindowOptions{})
	gone.window(render.WindowOptions{}).Close()
	gone.d.Close()
	defer b.d.Close()
	defer y.Close()
	defer x.Close()
	if _, ok := x.card.Device.(*testCard).Device.(losable); !ok {
		t.Skip("the driver runs in the app")
	}
	for _, f := range []*fixture{a, b, gone} {
		for len(f.woken) > 0 {
			<-f.woken
		}
	}
	if err := x.Err(); err != nil {
		t.Fatal(err)
	}
	lose(t, x.card.Device.(*testCard).Device)
	x.card.Device.(*testCard).gone()
	for i, f := range []*fixture{a, b} {
		select {
		case <-f.woken:
		case <-time.After(10 * time.Second):
			t.Fatalf("display %d wasn't woken", i)
		}
	}
	if x.Err() == nil || y.Err() == nil {
		t.Error("woken without an error")
	}
	if len(gone.woken) > 0 {
		t.Error("a closed display was woken")
	}
}

// A card that fails on the last frame of a window is noticed though the app
// draws no other one (#512), and a window at rest isn't looked at for ever.
func TestDisplaysLastFrameFails(t *testing.T) {
	a := newFixture(t, 1)
	defer a.d.Close()
	x := a.window(render.WindowOptions{})
	defer x.Close()
	size := image.Pt(16, 16)
	for range 3 {
		begin(t, x, size, image.Rectangle{Max: size}).Clear(gfx.RGB(1, 2, 3))
		end(t, x, nil, nil)
	}
	// woken waits as a window does.
	woken := func(limit time.Duration) (error, bool) {
		for over := time.After(limit); ; {
			select {
			case <-a.woken:
				if err := x.Err(); err != nil {
					return err, true
				}
			case <-over:
				return nil, x.looking
			}
		}
	}
	if err, looking := woken(2*restPause + restPause/2); err != nil || looking {
		t.Fatalf("at rest: %v, still looking: %v", err, looking)
	}
	begin(t, x, size, image.Rectangle{Max: size}).Clear(gfx.RGB(4, 5, 6))
	end(t, x, nil, nil)
	failed := errors.New("the last frame failed")
	x.card.Device.(*testCard).fate.Store(&failed)
	if err, _ := woken(10 * time.Second); err != failed {
		t.Errorf("the window learned of %v", err)
	}
}

// All that wait learn that the card can't be opened.
func TestDisplaysNoCard(t *testing.T) {
	a := newFixture(t, 1)
	b := a.another()
	old := openCard
	defer func() { openCard = old }()
	failed := errors.New("no card today")
	let := make(chan bool)
	openCard = func(uint64) (device.Device, error) { <-let; return nil, failed }
	for _, f := range []*fixture{a, b} {
		if w, err := f.newWindow(render.WindowOptions{}); w != nil || err != nil {
			t.Fatalf("NewWindow = %v, %v", w, err)
		}
	}
	close(let)
	for _, f := range []*fixture{a, b, a.another(), a.another(), a.another()} { // it isn't a loss
		if f.d.opening == nil {
			f.newWindow(render.WindowOptions{})
		}
		f.wait()
		if _, err := f.newWindow(render.WindowOptions{}); !errors.Is(err, failed) || !errors.Is(err, render.ErrUnsupported) {
			t.Errorf("NewWindow: %v", err)
		}
	}
	b.d.Close()
}

// A driver that crashes while the card is opened is one more loss, no reason
// to give the card up for good (#373).
func TestDisplaysCrashWhileOpening(t *testing.T) {
	if errCrash == nil {
		t.Skip("a driver that fails ends the app here")
	}
	a := newFixture(t, 1)
	b := a.another()
	real := openCard
	defer func() { openCard = real }()
	asked := make(chan struct{}) // the card must not have failed before b asks
	crash := func(uint64) (device.Device, error) {
		<-asked
		return nil, fmt.Errorf("%w: killed", errCrash)
	}
	fails := func() {
		t.Helper()
		for _, f := range []*fixture{a, b} { // both wait for the same card
			if w, err := f.newWindow(render.WindowOptions{}); w != nil || err != nil {
				t.Fatalf("NewWindow = %v, %v while the card opens", w, err)
			}
		}
		close(asked)
		for _, f := range []*fixture{a, b} {
			f.wait()
			if w, err := f.newWindow(render.WindowOptions{}); w != nil || !errors.Is(err, errCrash) || errors.Is(err, render.ErrUnsupported) {
				t.Fatalf("NewWindow = %v, %v", w, err)
			}
		}
	}

	x := a.window(render.WindowOptions{})
	kill(t, x.card.Device)
	x.Close()
	openCard = crash
	fails()
	for range 5 { // more windows don't use up the reopenings
		if w, err := b.newWindow(render.WindowOptions{}); w != nil || !errors.Is(err, errCrash) || errors.Is(err, render.ErrUnsupported) {
			t.Fatalf("NewWindow = %v, %v right after a crash", w, err)
		}
	}
	rested(a)
	openCard = real
	x = a.window(render.WindowOptions{}) // the card is back
	if n := a.d.opens(); n != 3 {
		t.Errorf("opened %d times", n)
	}
	for a.d.opens() <= reopenings {
		kill(t, x.card.Device)
		x.Close()
		x = a.window(render.WindowOptions{})
	}
	kill(t, x.card.Device)
	x.Close()
	if w, err := a.newWindow(render.WindowOptions{}); w != nil || err == nil || errors.Is(err, render.ErrUnsupported) {
		t.Errorf("NewWindow = %v, %v after too many losses", w, err)
	}
	b.d.Close()
}

// A card that is away, as while Windows updates its driver, isn't given up
// however long that takes, but asked for less often (#511).
func TestDisplaysCardAway(t *testing.T) {
	a := newFixture(t, 1)
	b := a.another()
	defer b.d.Close()
	x := a.window(render.WindowOptions{})
	kill(t, x.card.Device)
	x.Close()
	opened := a.slot().opened

	real := openCard
	defer func() { openCard = real }()
	tries := make(chan struct{})
	openCard = func(uint64) (device.Device, error) {
		<-tries // NewWindow has returned
		return nil, fmt.Errorf("gone: %w", errAway)
	}
	refused := func(f *fixture) {
		t.Helper()
		w, err := f.newWindow(render.WindowOptions{})
		if w != nil || !errors.Is(err, errAway) || errors.Is(err, render.ErrUnsupported) {
			t.Fatalf("NewWindow = %v, %v", w, err)
		}
		if !errors.Is(err, render.ErrBusy) { // or the window counts it as a failure
			t.Fatalf("%v isn't an ErrBusy", err)
		}
	}
	for i := range 20 {
		if w, err := a.newWindow(render.WindowOptions{}); w != nil || err != nil {
			t.Fatalf("%d: NewWindow = %v, %v while the card opens", i, w, err)
		}
		tries <- struct{}{}
		a.wait()
		refused(a)
		refused(b) // without another try, for which nobody would wait
		s := a.slot()
		if want := min(crashPause<<min(i, 6), longestPause); s.pause != want {
			t.Errorf("%d: a pause of %v, want %v", i, s.pause, want)
		}
		rested(a)
	}
	if s := a.slot(); s.opens != 1 || s.opened != opened {
		t.Errorf("counts as opened %d times, %v later", s.opens, s.opened.Sub(opened))
	}
	openCard = real
	x = a.window(render.WindowOptions{}) // the card is back
	y := b.window(render.WindowOptions{})
	if x.card != y.card || a.slot().missed != 0 {
		t.Errorf("two cards, or still away: %+v", a.slot())
	}
	x.Close()
	y.Close()
}

// A card that has worked and now isn't found, or that its driver can't start,
// as after a long sleep, is only away. For a card that never worked, the same
// error is final.
func TestDisplaysCardNotFound(t *testing.T) {
	f := newFixture(t, 1)
	real := openCard
	defer func() { openCard = real }()
	x := f.window(render.WindowOptions{})
	kill(t, x.card.Device)
	x.Close()
	opened := f.slot().opened
	none := errors.New("no graphics card can be used")
	tries := make(chan struct{})
	openCard = func(uint64) (device.Device, error) {
		<-tries // so that it isn't done before NewWindow returns
		return nil, none
	}
	for i := range 6 {
		if w, err := f.newWindow(render.WindowOptions{}); w != nil || err != nil {
			t.Fatalf("%d: NewWindow = %v, %v while the card opens", i, w, err)
		}
		tries <- struct{}{}
		f.wait()
		w, err := f.newWindow(render.WindowOptions{})
		if w != nil || !errors.Is(err, none) || errors.Is(err, render.ErrUnsupported) || !errors.Is(err, render.ErrBusy) {
			t.Fatalf("%d: NewWindow = %v, %v", i, w, err)
		}
		rested(f)
	}
	if s := f.slot(); s.opens != 1 || s.opened != opened {
		t.Errorf("counts as opened %d times", s.opens)
	}
	openCard = real
	f.window(render.WindowOptions{}).Close()
}

// slot returns a copy of the only slot.
func (f *fixture) slot() slot {
	f.d.cards.mu.Lock()
	defer f.d.cards.mu.Unlock()
	return *f.d.cards.slots[f.d.number]
}

// rested makes the last failure one that was some time ago.
func rested(f *fixture) {
	f.d.cards.mu.Lock()
	defer f.d.cards.mu.Unlock()
	for _, s := range f.d.cards.slots {
		s.failed = s.failed.Add(-s.pause)
	}
}

// A driver that crashes each time is left alone for a while.
func TestDisplaysCrashAlways(t *testing.T) {
	if errCrash == nil {
		t.Skip("a driver that fails ends the app here")
	}
	a := newFixture(t, 1)
	real := openCard
	defer func() { openCard = real }()
	n := 0
	asked := make(chan struct{})
	openCard = func(uint64) (device.Device, error) {
		<-asked // NewWindow has returned
		n++
		return nil, fmt.Errorf("%w: killed", errCrash)
	}
	for i := range reopenings + 1 {
		if w, err := a.newWindow(render.WindowOptions{}); w != nil || err != nil {
			t.Fatalf("%d: NewWindow = %v, %v while the card opens", i, w, err)
		}
		asked <- struct{}{}
		a.wait()
		if _, err := a.newWindow(render.WindowOptions{}); err == nil || errors.Is(err, render.ErrUnsupported) {
			t.Fatalf("%d: NewWindow: %v", i, err)
		}
		rested(a)
	}
	if _, err := a.newWindow(render.WindowOptions{}); err == nil || errors.Is(err, render.ErrUnsupported) || !strings.Contains(err.Error(), "killed") || n != reopenings+1 {
		t.Errorf("NewWindow: %v after %d crashes", err, n)
	}
}

// Windows on several goroutines draw with the same card at the same time,
// also the same pictures.
func TestDisplaysAtOnce(t *testing.T) {
	probe := newFixture(t, 1)
	probe.window(render.WindowOptions{}).Close() // skips the test without a driver
	probe.d.Close()
	const w, h, frames = 120, 90, 25
	a := newFixture(t, 2)
	shared := []*gfx.Surface{pattern(300, 260, 1), pattern(20, 20, 2), pattern(64, 9, 3)}
	draw := func(c gfx.Canvas, seed uint64) {
		r := rand.New(rand.NewPCG(seed, 5))
		c.Clear(gfx.RGB(uint8(seed), 100, 200))
		for range 12 {
			s := shared[r.IntN(len(shared))]
			c.DrawImage(s, gfx.Rect{X: float64(r.IntN(100) - 50), Y: float64(r.IntN(100) - 50), W: float64(s.W), H: float64(s.H)})
			c.SaveLayer(0.5, gfx.SrcOver)
			c.FillRect(gfx.Rect{X: float64(r.IntN(w)), W: 20, H: 20}, gfx.RGB(uint8(r.IntN(256)), 9, 9))
			c.Restore()
		}
		c.DrawShadow(new(gfx.Path).RoundRect(gfx.Rect{X: 30, Y: 30, W: 40, H: 30}, 5), gfx.Pt(1, 2), 6, gfx.RGB(0, 0, 0))
	}
	var wait sync.WaitGroup
	for g := range uint64(4) {
		f := a.another()
		wait.Add(1)
		go func() {
			defer wait.Done()
			defer f.d.Close()
			s := f.late()
			if s == nil {
				return
			}
			defer s.Close()
			for i := range uint64(frames) {
				size := image.Pt(w, h)
				for until := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
					ok, err := s.Ready(size)
					if ok {
						break
					}
					if err != nil || time.Now().After(until) {
						t.Errorf("Ready: %v", err)
						return
					}
				}
				c, err := s.Begin(size, image.Rectangle{Max: size})
				if err != nil {
					t.Error(err)
					return
				}
				draw(c, g*100+i)
				if err := s.End(nil, nil); err != nil {
					t.Error(err)
					return
				}
				want := gfx.NewSurface(w, h)
				draw(want, g*100+i)
				got := f.last().read()
				for k := range want.Pix {
					if d := int(got.Pix[k]) - int(want.Pix[k]); d > 3 || d < -3 {
						t.Errorf("window %d, frame %d: byte %d is %d, want %d", g, i, k, got.Pix[k], want.Pix[k])
						return
					}
				}
			}
		}()
	}
	wait.Wait()
	a.d.cards.mu.Lock()
	defer a.d.cards.mu.Unlock()
	if n := a.d.cards.slots[1].opens; n > 1 {
		t.Errorf("opened %d times", n)
	}
}

// late is window for a goroutine that isn't the test's.
func (f *fixture) late() *surface {
	for {
		w, err := f.newWindow(render.WindowOptions{})
		if err != nil {
			f.t.Error(err)
			return nil
		}
		if w != nil {
			return w.(*surface)
		}
		select {
		case <-f.woken:
		case <-time.After(30 * time.Second):
			f.t.Error("the card wasn't opened")
			return nil
		}
	}
}

// sharingCard is a card that can draw from the memory of others.
type sharingCard struct {
	device.Device
	refilled int
}

var errShared = errors.New("asked for planes")

func (c *sharingCard) Planes(vidframe.Shared, [2]device.Format) ([2]device.Texture, error) {
	return [2]device.Texture{}, errShared
}
func (c *sharingCard) Refilled([2]device.Texture) { c.refilled++ }

// The painter, which gets an openedCard, reaches the card's own memory sharing.
func TestOpenedCardShares(t *testing.T) {
	c := &sharingCard{}
	var d device.Device = &openedCard{Device: c}
	s, ok := d.(device.Sharer)
	if !ok {
		t.Fatal("no device.Sharer")
	}
	if _, err := s.Planes(vidframe.Shared{}, [2]device.Format{}); err != errShared {
		t.Errorf("Planes: %v", err)
	}
	if s.Refilled([2]device.Texture{}); c.refilled != 1 {
		t.Error("Refilled wasn't passed on")
	}
	s = &openedCard{Device: struct{ device.Device }{}}
	if _, err := s.Planes(vidframe.Shared{}, [2]device.Format{}); err != errNoSharing {
		t.Errorf("Planes of a card that can't: %v", err)
	}
}
