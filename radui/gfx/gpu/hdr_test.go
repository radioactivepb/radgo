//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

package gpu

import (
	"encoding/binary"
	"errors"
	"image"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// highlight returns a frame of HDR10 that is brighter than white all over.
func highlight(t *testing.T) *video.Frame {
	t.Helper()
	f, err := video.NewFrame(video.P010, 32, 16)
	if err != nil {
		t.Fatal(err)
	}
	f.Color = media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}
	for i, plane := range f.Planes {
		for k := 0; k+2 <= len(plane); k += 2 {
			binary.LittleEndian.PutUint16(plane[k:], [2]uint16{740, 512}[i]<<6)
		}
	}
	return f
}

// cinema is a window with a border, things in it, and a film.
type cinema struct {
	*inFrame
	t     *testing.T
	film  *video.Frame
	where image.Rectangle
	asked int // how often the window wanted to be drawn again
}

func newCinema(f *fixture) *cinema { return newCinemaAt(f, image.Rect(6, 11, 130, 92)) }

// newCinemaAt returns one whose border is around at.
func newCinemaAt(f *fixture, at image.Rectangle) *cinema {
	t := f.t
	x := &cinema{inFrame: newInFrame(f, image.Pt(140, 100), at, 3), t: t, film: highlight(t), where: image.Rect(70, 30, 110, 60)}
	if !x.s.card.Info().Has(device.RGBA16F) {
		t.Skip("the card can't draw on floats")
	}
	return x
}

// frame draws one: with the film or not, and all of it if the canvas isn't
// kept. It compares everything but the film to what the window should show.
func (x *cinema) frame(film bool) (kept bool) {
	x.t.Helper()
	if x.s.Again() {
		x.asked++
	}
	c := begin(x.t, x.s, x.size, x.at)
	kept = c.Kept()
	if !kept {
		c.DrawImage(x.want, gfx.Rect{W: float64(x.want.W), H: float64(x.want.H)})
	}
	damage := draw(x.r, image.Pt(30, 30), 1, c, x.want)
	r := gfx.Rect{X: float64(x.where.Min.X), Y: float64(x.where.Min.Y), W: float64(x.where.Dx()), H: float64(x.where.Dy())}
	if film {
		x.film.Draw(c, r)
		damage = append(damage, x.where)
	}
	end(x.t, x.s, damage, nil)
	got, want := x.c.read(), composed(x.size, x.at, x.want, x.bd)
	out := x.where.Add(x.at.Min)
	most, at := 0, image.Point{}
	for y := range want.H {
		for i := range want.W {
			if image.Pt(i, y).In(out) {
				continue
			}
			for k := range 4 {
				d := int(got.Pix[y*got.Stride+4*i+k]) - int(want.Pix[y*want.Stride+4*i+k])
				if d = max(d, -d); d > most {
					most, at = d, image.Pt(i, y)
				}
			}
		}
	}
	limit := 0
	if x.wide() {
		limit = 1
	}
	if most > limit {
		x.t.Fatalf("the window's colours are off by %d at %v, wide: %v", most, at, x.wide())
	}
	return kept
}

func (x *cinema) wide() bool { return x.c.shown.tex.Format() == device.RGBA16F }

// light returns the middle of the film as the screen shows it; 255 is white.
func (x *cinema) light() float64 {
	m := x.where.Add(x.at.Min)
	i := 4 * ((m.Min.Y+10)*x.size.X + m.Min.X + 10)
	if x.wide() {
		return x.c.floats()[i]
	}
	return float64(x.c.read().Pix[i])
}

// ready draws the film until the window is a wide one.
func (x *cinema) ready() {
	x.t.Helper()
	for late := time.Now().Add(20 * time.Second); !x.wide(); time.Sleep(time.Millisecond) {
		if x.frame(true); time.Now().After(late) {
			x.t.Fatal("the window doesn't get HDR")
		}
	}
}

// later has all that the window waits for be over.
func (x *cinema) later() {
	h := &x.s.hdr
	h.changed, h.lit, h.known = h.changed.Add(-hdrStay), h.lit.Add(-hdrFollow), h.known.Add(-h.look)
}

// A film gets its light, and nothing else in the window changes: not while it
// shows, nor in the frames where that begins and ends.
func TestHDR(t *testing.T) {
	t.Run("encoded", func(t *testing.T) { testHDR(t, false) })
	t.Run("plain", func(t *testing.T) { testHDR(t, true) })
}

func testHDR(t *testing.T, plain bool) {
	f := newFixture(t, 3)
	x := newCinema(f)
	if plain {
		x.s.Close()
		x = newCinemaAt(f, image.Rect(0, 0, 140, 100))
	}
	defer x.s.Close()
	x.c.plain = plain
	x.frame(true)
	if x.wide() || x.s.HDR() || x.light() != 255 {
		t.Fatal("HDR on a screen that can't")
	}
	x.c.headroom = 4
	x.ready()
	if got := x.light(); got < 300 || !x.s.HDR() {
		t.Errorf("the film has %v, HDR is %v", got, x.s.HDR())
	}
	for range 4 {
		if !x.frame(true) {
			t.Error("a film that goes on draws the whole window")
		}
	}
	n := x.c.turns
	if made := x.s.hdr.encoded != nil; made == plain {
		t.Errorf("a texture for what is encoded: %v", made)
	}
	if x.c.rests > 0 {
		t.Error("the chain may forget of HDR, but the film goes on")
	}

	// It ends. A frame that draws a part doesn't say so, but the next whole
	// one does.
	x.frame(false)
	if !x.wide() || x.s.Again() {
		t.Error("the window changes at once")
	}
	x.later()
	if !x.s.Again() || x.s.Again() {
		t.Error("the window doesn't ask once for a whole frame")
	}
	if x.frame(false) {
		t.Error("the frame that looks for the film isn't a whole one")
	}
	if x.s.HDR() {
		t.Error("HDR without a film")
	}
	x.frame(false)
	if x.later(); x.wide() {
		x.frame(false)
	}
	if x.wide() || x.s.hdr.encoded != nil || x.c.turns != n+1 {
		t.Errorf("without a film the window stays wide; %d changes", x.c.turns-n)
	}
	if x.c.rests != 1 {
		t.Errorf("the chain was told %d times that the film is over", x.c.rests)
	}
	for range 4 {
		x.later()
		if x.s.Again() || !x.frame(false) {
			t.Error("a window without a film is drawn again")
		}
	}

	// And one that never got its light.
	x.c.headroom = 1
	x.frame(true)
	if x.s.whole = false; x.c.rests != 1 {
		t.Error("the chain may forget of HDR when a film begins")
	}
	if x.frame(false); x.c.rests != 2 || x.c.turns != n+1 {
		t.Errorf("told %d times that films are over; %d changes", x.c.rests, x.c.turns-n)
	}
}

// A film that stands still while something else moves is looked for, but ever
// less often.
func TestHDRPaused(t *testing.T) {
	f := newFixture(t, 2)
	x := newCinema(f)
	defer x.s.Close()
	x.c.headroom = 4
	x.ready()
	for i, want := 0, hdrLook; i < 8; i++ {
		x.frame(false)
		if got := x.s.hdr.look; got != want {
			t.Fatalf("look %d: after %v, want %v", i, got, want)
		}
		x.later()
		if !x.s.Again() {
			t.Fatal("the film isn't looked for")
		}
		if x.frame(true) { // a whole one
			t.Error("the canvas was kept")
		}
		want = min(2*want, hdrLookLongest)
	}
	x.frame(true)
	if got := x.s.hdr.look; got != hdrLook || !x.wide() {
		t.Errorf("once the film goes on: %v", got)
	}
}

// Whatever changes from frame to frame, a window changes no more than once in
// hdrStay.
func TestHDRSteady(t *testing.T) {
	f := newFixture(t, 2)
	x := newCinema(f)
	defer x.s.Close()
	x.c.headroom = 4
	x.ready()
	n, start := x.c.turns, time.Now()
	r := rand.New(rand.NewPCG(4, 4))
	for range 60 {
		x.c.headroom = []float64{1, 4}[r.IntN(2)] // between two screens
		if r.IntN(3) == 0 {
			x.s.whole = false // as after a change of the size
		}
		x.frame(r.IntN(2) == 0)
	}
	if most := 1 + int(time.Since(start)/hdrStay); x.c.turns-n > most {
		t.Errorf("%d changes in %v", x.c.turns-n, time.Since(start))
	}

	// The display is woken when one is due, though nobody draws.
	x.c.headroom = 1
	x.frame(true)
	if x.wide() {
		if !f.poll(x.s.Again, hdrStay+5*time.Second, x.s) {
			t.Error("the change never comes")
		}
		if x.frame(true); x.wide() {
			t.Error("the window is still a wide one")
		}
	}

	// But if the system takes no such pictures any more, it changes at once.
	x.c.headroom = 4
	x.later()
	x.ready()
	x.c.headroom = 0
	if !x.s.Again() {
		t.Error("the window isn't drawn again")
	}
	if x.frame(true); x.wide() {
		t.Error("a wide picture where there can be none")
	}
}

// When the screen gets brighter or darker, the whole film does.
func TestHDRFollows(t *testing.T) {
	f := newFixture(t, 2)
	x := newCinema(f)
	defer x.s.Close()
	x.c.headroom = 2
	x.ready()
	before := x.light()
	x.later()
	x.frame(true)
	n := x.c.turns
	x.c.headroom = 8
	if !x.s.Again() {
		t.Error("a film that stands still isn't drawn again")
	}
	if x.frame(true) {
		t.Error("only a part of the window was drawn")
	}
	if after := x.light(); after < before*1.05 || x.c.turns != n {
		t.Errorf("the film had %v, and has %v; %d changes", before, after, x.c.turns-n)
	}
	x.c.headroom = 3
	if !x.frame(true) {
		t.Error("the window follows each step at once")
	}
}

// full is a card that has no memory for textures of floats.
type full struct {
	device.Device
	full bool
}

func (d *full) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	if d.full && f == device.RGBA16F {
		return nil, errors.New("no memory")
	}
	return d.Device.NewTexture(f, w, h, target)
}

// Without the memory for it a film looks as on any screen, and the window goes
// on.
func TestHDRNoMemory(t *testing.T) {
	f := newFixture(t, 2)
	old := openCard
	var card *full
	openCard = func(n uint64) (device.Device, error) {
		d, err := old(n)
		if err != nil {
			return nil, err
		}
		c := d.(*testCard)
		card = &full{Device: c.Device, full: true}
		c.Device = card
		return c, nil
	}
	defer func() { openCard = old }()
	x := newCinema(f)
	defer x.s.Close()
	x.c.headroom = 4
	for late := time.Now().Add(20 * time.Second); !x.s.hdr.refused; time.Sleep(time.Millisecond) {
		if x.frame(true); time.Now().After(late) {
			t.Fatal("nobody asked for memory")
		}
	}
	x.later()
	if x.frame(true); x.wide() || x.s.Again() || x.c.turns != 0 {
		t.Error("the window changed or wants to")
	}
	x.s.whole = false
	x.frame(false) // the film ends
	card.full = false
	x.ready() // and another one begins
	x.frame(true)

	// It lasts for the picture, but not for a canvas of another size.
	x.s.canvas.SetLight(nil)
	x.s.whole = false
	card.full = true
	x.frame(true)
	if x.s.HDR() || x.light() > 256 {
		t.Error("HDR on a canvas of bytes")
	}
	x.later()
	if x.frame(true); x.wide() {
		t.Error("the window stays a wide one")
	}
}

// A window with a film can move to a new card.
func TestHDRRenew(t *testing.T) {
	f := newFixture(t, 2)
	x := newCinema(f)
	defer x.s.Close()
	x.c.headroom = 4
	x.ready()
	light := x.light()
	grow(x.s, renewAnyway+1)
	for late := time.Now().Add(20 * time.Second); x.c.renewed == 0; time.Sleep(time.Millisecond) {
		if !x.frame(true) {
			t.Fatal("the canvas has lost its pixels")
		}
		if time.Now().After(late) {
			t.Fatal("the window doesn't move")
		}
	}
	if !x.wide() || !x.frame(false) || x.light() != light {
		t.Errorf("the film had %v and has %v", light, x.light())
	}
}

// RADUI_HDR=off keeps windows as they are on any screen.
func TestHDROff(t *testing.T) {
	t.Setenv("RADUI_HDR", "off")
	f := newFixture(t, 2)
	x := newCinema(f)
	defer x.s.Close()
	x.c.headroom = 4
	for range 20 {
		x.frame(true)
		time.Sleep(5 * time.Millisecond)
	}
	if x.wide() || x.c.turns > 0 || x.s.Again() {
		t.Error("HDR, though it is turned off")
	}
}
