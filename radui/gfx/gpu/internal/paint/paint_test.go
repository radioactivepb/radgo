package paint

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"iter"
	"math"
	"os"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// need is what RADUI_GPU_TEST says. With "need" a test fails instead of being
// skipped when it finds nothing to draw with, neither a card nor a program that
// stands for one. Any other value is a part of the name of the card to use.
var need = os.Getenv("RADUI_GPU_TEST")

// openDevice is in a file for each system. It opens the first device whose
// name has the text in it, also one that is a program. A test fails if log is
// called with a mistake that the system's validation layer found; it can be
// called from any goroutine. checked turns that layer on.
var _ func(name string, checked bool, log func(mistake string)) (device.Device, error) = openDevice

// errNoDevice says that this system cannot have a device, whatever
// RADUI_GPU_TEST asks for.
var errNoDevice = errors.New("there is no device for this system")

func open(t testing.TB) device.Device {
	t.Helper()
	_, checked := t.(*testing.T) // not in benchmarks
	name := need
	if need == "need" {
		name = ""
	}
	var mu sync.Mutex
	var mistakes []string
	d, err := openDevice(name, checked, func(s string) { mu.Lock(); mistakes = append(mistakes, s); mu.Unlock() })
	if err != nil {
		if need != "" && !errors.Is(err, errNoDevice) {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	t.Cleanup(func() {
		d.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, s := range mistakes {
			t.Error(s)
		}
	})
	return &noRead{d, t}
}

// noRead fails the test when the painting reads pixels back, which only
// tests may do.
type noRead struct {
	device.Device
	t testing.TB
}

func (d *noRead) under() device.Device { return d.Device }

func (d *noRead) Read(device.Texture, image.Rectangle, []byte, int) error {
	d.t.Error("Device.Read is called")
	return errors.New("no reading")
}

func newCanvas(t testing.TB, p *Painter, w, h int) *Canvas {
	t.Helper()
	c, err := p.NewCanvas(w, h)
	if err != nil {
		hangtest.Check(t, err)
		t.Fatal(err)
	}
	return c
}

func begin(t testing.TB, c *Canvas) {
	t.Helper()
	if err := c.Begin(); err != nil {
		hangtest.Check(t, err)
		t.Fatal(err)
	}
}

// end sends a frame off and waits for it, as windows do: a slow card would
// fall ever further behind otherwise, and End would fail with
// device.ErrBusy.
func end(t testing.TB, c *Canvas) {
	t.Helper()
	f, err := c.End(nil)
	if err != nil {
		hangtest.Check(t, err)
		t.Fatal(err)
	}
	if !f.Wait(time.Minute) {
		t.Fatal("the card doesn't get done")
	}
	collect(t, c.p.dev)
}

// collect has the scene drawn again if the card hung. Metal tells of that
// only when the frames are collected, as Idle does.
func collect(t testing.TB, d device.Device) {
	if u, ok := d.(interface{ under() device.Device }); ok {
		d = u.under()
	}
	if i, ok := d.(interface{ Idle() (bool, error) }); ok {
		_, err := i.Idle()
		hangtest.Check(t, err)
	}
}

func read(t testing.TB, c *Canvas) *gfx.Surface {
	t.Helper()
	s := gfx.NewSurface(c.size.X, c.size.Y)
	if err := c.p.dev.(*noRead).Device.Read(c.Texture(), image.Rectangle{Max: c.size}, s.Pix, s.Stride); err != nil {
		hangtest.Check(t, err)
		t.Fatal(err)
	}
	return s
}

// difference counts the pixels that are off by more than limit, and says
// where the worst one is.
func difference(got, want *gfx.Surface, limit int) (n int, worst string) {
	most := 0
	for y := range want.H {
		for x := range want.W {
			g, w := got.Pix[y*got.Stride+x*4:][:4], want.Pix[y*want.Stride+x*4:][:4]
			off := 0
			for k := range g {
				off = max(off, int(g[k])-int(w[k]), int(w[k])-int(g[k]))
			}
			if off > limit {
				n++
			}
			if off > most {
				most = off
				worst = fmt.Sprintf("off by %d at (%d,%d): %v, want %v", off, x, y, g, w)
			}
		}
	}
	return n, worst
}

// ahead makes n things, several at a time, and hands them out in order. What the
// processor draws to compare with takes far longer than what the card does.
func ahead[T any](n int, one func(i int) T) iter.Seq2[int, T] {
	return func(yield func(int, T) bool) {
		made := make(chan chan T, runtime.GOMAXPROCS(0))
		stop := make(chan struct{})
		var wg sync.WaitGroup
		defer wg.Wait()
		defer close(stop)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range n {
				x := make(chan T, 1)
				select {
				case made <- x:
				case <-stop:
					return
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer close(x) // also if it fails the test
					x <- one(i)
				}()
			}
		}()
		for i := range n {
			if !yield(i, <-<-made) {
				return
			}
		}
	}
}

// drawing is what the scenes of a seed are, and look like on a Surface.
type drawing struct {
	scenes [][]call
	want   *gfx.Surface
}

// newDrawing draws the scenes of a seed up to the given call of each frame.
func newDrawing(w, h int, seed uint64, most int, effects bool) drawing {
	d := drawing{want: gfx.NewSurface(w, h)}
	g := newGen(seed, w, h)
	g.effects = effects
	for range 2 {
		list := g.scene(4 + g.IntN(20))
		n := min(most, len(list))
		most -= n
		list = list[:n]
		d.scenes = append(d.scenes, list)
		for _, q := range list {
			q.do(d.want)
		}
		for range list {
			d.want.Restore()
		}
		d.want.ResetState()
	}
	return d
}

// on draws the scenes on a card, and returns the picture.
func (d drawing) on(t testing.TB, c *Canvas) *gfx.Surface {
	t.Helper()
	if err := c.Resize(c.Size()); err != nil {
		t.Fatal(err)
	}
	for _, list := range d.scenes {
		begin(t, c)
		for _, q := range list {
			q.do(c)
		}
		for range list {
			c.Restore()
		}
		end(t, c)
	}
	return read(t, c)
}

// Random scenes look as on a Surface.
func TestRandom(t *testing.T) {
	defer hangtest.Scene(t, func() { TestRandom(t) })()
	const w, h = 200, 150
	d := open(t)
	limit := 2 // the software driver rounds twice in modes such as Xor
	if !d.Info().Software {
		limit = 3 // some cards round differently when they blend
	}
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	seeds := 400
	if testing.Short() {
		seeds = 80
	}
	total, bad := 0, 0
	for seed, d := range ahead(seeds, func(i int) drawing { return newDrawing(w, h, uint64(i), 1000, false) }) {
		n, _ := difference(d.on(t, c), d.want, limit)
		total += w * h
		bad += n
		if n <= 10 {
			continue // edges between colours, and hues of what is nearly grey
		}
		// Find the call that does it.
		for i := range 1000 {
			d := newDrawing(w, h, uint64(seed), i, false)
			if n, worst := difference(d.on(t, c), d.want, limit); n > 0 {
				t.Errorf("seed %d: %d pixels, %s, after", seed, n, worst)
				for _, s := range d.scenes {
					for _, q := range s {
						t.Logf("\t%v", q)
					}
				}
				break
			}
		}
	}
	t.Logf("%d of %d pixels are off by more than %d", bad, total, limit)
	if bad > total/100000 {
		t.Error("too many")
	}
}

// Random scenes with shadows, blurs and filters among the calls look
// about as on a Surface: large blurs are approximations of their own, and
// colour matrices can make much of a small difference.
func TestRandomEffects(t *testing.T) {
	t.Parallel()
	drawRandomEffects(t)
}

func drawRandomEffects(t *testing.T) {
	defer hangtest.Scene(t, func() { drawRandomEffects(t) })()
	const w, h, limit = 200, 150, 4
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	seeds := 300
	if testing.Short() {
		seeds = 60
	}
	total, bad := 0, 0
	for seed, d := range ahead(seeds, func(i int) drawing { return newDrawing(w, h, uint64(i), 1000, true) }) {
		n, worst := difference(d.on(t, c), d.want, limit)
		total += w * h
		bad += n
		if n > w*h/50 {
			t.Logf("seed %d: %d pixels, %s", seed, n, worst)
		}
	}
	t.Logf("%d of %d pixels are off by more than %d", bad, total, limit)
	if bad > total/20000 {
		t.Error("too many")
	}
}

// A canvas that was larger before keeps its texture, and what is in that
// outside of the canvas doesn't show anywhere.
func TestSmallerCanvas(t *testing.T) {
	defer hangtest.Scene(t, func() { TestSmallerCanvas(t) })()
	p := New(open(t), 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 100, 100)
	defer c.Close()
	if err := c.Resize(300, 260); err != nil {
		t.Fatal(err)
	}
	begin(t, c)
	c.Clear(gfx.RGB(255, 0, 255))
	end(t, c)
	large := c.Texture()
	if z := large.Size(); z.X <= 300 || z.Y <= 260 {
		t.Errorf("no room to grow in %v", z)
	}
	if err := c.Resize(200, 150); err != nil {
		t.Fatal(err)
	}
	for seed, d := range ahead(60, func(i int) drawing { return newDrawing(200, 150, uint64(i), 1000, i%2 > 0) }) {
		// As in the tests of the same scenes on a canvas of the right size.
		if n, worst := difference(d.on(t, c), d.want, 8); n > 30 {
			t.Errorf("seed %d: %d pixels, %s", seed, n, worst)
		}
	}
	if c.Texture() != large {
		t.Error("a smaller canvas has got a new texture")
	}
	if err := c.Resize(3000, 1000); err != nil {
		t.Fatal(err)
	}
	if err := c.Resize(200, 150); err != nil {
		t.Fatal(err)
	}
	if z := c.Texture().Size(); z.X*z.Y > 1<<20 {
		t.Errorf("a small canvas keeps a texture of %v", z)
	}
}

// A widget asks for the clip to leave out what isn't seen, so it must hold
// all that a Surface's does. A path's may be a pixel larger.
// Not compared: layers with filters, which take in other amounts around it.
func TestClip(t *testing.T) {
	defer hangtest.Scene(t, func() { TestClip(t) })()
	const w, h = 200, 150
	p := New(open(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	for seed := range uint64(40) {
		begin(t, c)
		s := gfx.NewSurface(w, h)
		for i, k := range newGen(seed, w, h).scene(120) {
			k.do(c)
			k.do(s)
			if got, want := c.Clip(), s.Clip(); !want.In(got) || !got.In(want.Inset(-1)) && !got.Empty() {
				t.Fatalf("seed %d, call %d, %v: the clip is %v, a Surface's %v", seed, i, k, got, want)
			}
		}
		end(t, c)
	}
}

// Drawing in clipped parts gives the pixels of drawing it whole.
func TestDamage(t *testing.T) {
	defer hangtest.Scene(t, func() { TestDamage(t) })()
	const w, h = 160, 120
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, w, h), newCanvas(t, p, w, h)
	defer a.Close()
	defer b.Close()
	for seed := range uint64(60) {
		g := newGen(seed, w, h)
		// In a part that a clip path covers fully the card blends itself,
		// and the software driver rounds twice in some modes.
		limit := 2
		if g.plain = seed%2 == 0; g.plain {
			limit = 0
		}
		var list []call
		depth := 0
		g.effects = true
		for _, q := range g.scene(30) {
			switch q.name {
			case "BackdropFilter":
				continue // it reads outside of the clip
			case "Save", "SaveLayer", "SaveFilterLayer":
				depth++
			case "Restore":
				if depth == 0 {
					continue
				}
				depth--
			case "ResetClip":
				continue
			}
			list = append(list, q)
		}
		for range depth {
			list = append(list, call{"Restore", nil, func(c gfx.Canvas) { c.Restore() }})
		}
		back := g.color()
		all := func(c *Canvas) {
			c.Save()
			c.Clear(back)
			for _, q := range list {
				q.do(c)
			}
			c.Restore()
		}
		begin(t, a)
		all(a)
		end(t, a)
		for y := 0; y < h; y += 47 {
			begin(t, b)
			for x := 0; x < w; x += 53 {
				b.Save()
				b.ClipRect(gfx.Rect{X: float64(x), Y: float64(y), W: 53, H: 47})
				all(b)
				b.Restore()
			}
			end(t, b)
		}
		if n, worst := difference(read(t, b), read(t, a), limit); n > 0 {
			t.Errorf("seed %d: %d pixels, %s", seed, n, worst)
		}
	}
}

func cover(s *gfx.Surface, c gfx.Color) {
	for y := range s.H {
		for x := range s.W {
			s.Set(x, y, c)
		}
	}
}

func at(t *testing.T, s *gfx.Surface, x, y int, want gfx.Color) {
	t.Helper()
	if got := s.Pixel(x, y); got != want {
		t.Errorf("(%d,%d) is %v, want %v", x, y, got, want)
	}
}

// A picture, mask or path is as it was when it was drawn, though it
// changes before the frame is sent off.
func TestChanges(t *testing.T) {
	defer hangtest.Scene(t, func() { TestChanges(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 60, 20)
	defer c.Close()
	red, green, blue := gfx.RGB(255, 0, 0), gfx.RGB(0, 255, 0), gfx.RGB(0, 0, 255)
	s := gfx.NewSurface(10, 10)
	m := &gfx.Mask{Pix: make([]uint8, 100), Stride: 10, W: 10, H: 10}
	begin(t, c)
	for i, k := range []gfx.Color{red, green, red, blue} {
		cover(s, k)
		c.DrawImage(s, gfx.Rect{X: float64(i * 10), W: 10, H: 10})
	}
	for i := range m.Pix {
		m.Pix[i] = 255
	}
	c.DrawMask(m, 40, 0, red)
	clear(m.Pix)
	c.DrawMask(m, 50, 0, red)
	if n := len(p.pictures); n != 3 {
		t.Errorf("%d pictures on the card, want 3", n)
	}
	end(t, c)
	cover(s, green)
	got := read(t, c)
	for i, k := range []gfx.Color{red, green, red, blue, red, {}} {
		at(t, got, i*10+5, 5, k)
	}
	// In the next frame too.
	begin(t, c)
	c.DrawImage(s, gfx.Rect{Y: 10, W: 10, H: 10})
	end(t, c)
	at(t, read(t, c), 5, 15, green)
}

// Pictures that no frame has used for longest go first, and none that the
// current frame needs.
func TestCache(t *testing.T) {
	defer hangtest.Scene(t, func() { TestCache(t) })()
	d := open(t)
	const size = 64 << 10 // which small pictures count as
	p := New(d, 4*size)
	defer p.Close()
	c := newCanvas(t, p, 100, 10)
	defer c.Close()
	s := gfx.NewSurface(10, 10)
	frame := func(from, to int) {
		begin(t, c)
		for i := from; i < to; i++ {
			cover(s, gfx.RGB(uint8(i), 0, 0))
			c.DrawImage(s, gfx.Rect{X: float64(i-from) * 10, W: 10, H: 10})
		}
		end(t, c)
		got := read(t, c)
		for i := from; i < to; i++ {
			at(t, got, (i-from)*10+5, 5, gfx.RGB(uint8(i), 0, 0))
		}
	}
	// A small picture is kept from the second time on.
	show := func(from, to int) {
		frame(from, to)
		frame(from, to)
	}
	show(0, 3)
	show(3, 4)
	if len(p.pictures) != 4 {
		t.Errorf("%d pictures, want 4", len(p.pictures))
	}
	show(0, 1)
	show(4, 5)
	if len(p.pictures) != 4 || p.size != 4*size {
		t.Errorf("%d pictures with %d bytes, want 4", len(p.pictures), p.size)
	}
	cover(s, gfx.RGB(0, 0, 0))
	begin(t, c)
	c.DrawImage(s, gfx.Rect{W: 10, H: 10})
	if len(p.pictures) != 4 || len(c.pictured) != 0 {
		t.Error("the picture that was drawn again is gone")
	}
	end(t, c)
	show(10, 20) // more than the limit in one frame
	if p.size > 4*size {
		t.Errorf("%d bytes are kept", p.size)
	}
}

// Two canvases that are drawn at once share pictures, whichever of the
// frames is sent off first, or never.
func TestTwoCanvases(t *testing.T) {
	defer hangtest.Scene(t, func() { TestTwoCanvases(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, 20, 10), newCanvas(t, p, 20, 10)
	defer a.Close()
	defer b.Close()
	s := gfx.NewSurface(10, 10)
	for i := range 4 {
		col := gfx.RGB(200, uint8(i), 1)
		cover(s, col)
		begin(t, a)
		begin(t, b)
		a.DrawImage(s, gfx.Rect{W: 10, H: 10})
		b.DrawImage(s, gfx.Rect{W: 10, H: 10})
		b.DrawImage(s, gfx.Rect{X: 10, W: 10, H: 10})
		if i == 3 {
			// b's frame uses the texture that a's failure gives up.
			a.fail(fmt.Errorf("on purpose"))
			if _, err := a.End(nil); err == nil || len(p.dead) != 1 {
				t.Errorf("End = %v, %d textures to be freed later", err, len(p.dead))
			}
		}
		end(t, b)
		at(t, read(t, b), 15, 5, col)
		if i == 1 {
			a.fail(fmt.Errorf("on purpose"))
			if _, err := a.End(nil); err == nil {
				t.Error("End says nothing about an error")
			}
			if len(p.pictures) != 0 {
				t.Errorf("%d pictures are left", len(p.pictures))
			}
			continue
		}
		if i == 3 {
			if len(p.dead) != 0 {
				t.Error("a texture that is no longer needed is kept")
			}
			continue
		}
		end(t, a)
		at(t, read(t, a), 5, 5, col)
	}
}

// scarce is a device that can have only so many textures, as a card has
// memory. It counts the frames that were given back.
type scarce struct {
	device.Device
	live    []device.Texture
	most    int
	dropped int
}

func (s *scarce) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	if len(s.live) >= s.most {
		return nil, errors.New("no memory")
	}
	t, err := s.Device.NewTexture(f, w, h, target)
	if err != nil {
		return nil, err
	}
	s.live = append(s.live, t)
	return &scarceTexture{t, s}, nil
}

func (s *scarce) Drop(f *device.Frame) { s.dropped++; s.Device.Drop(f) }

type scarceTexture struct {
	device.Texture
	s *scarce
}

func (t *scarceTexture) Free() {
	t.s.live = slices.DeleteFunc(t.s.live, func(x device.Texture) bool { return x == t.Texture })
	t.Texture.Free()
}

// real returns the frame with the textures of the device below s.
func (s *scarce) real(f *device.Frame) {
	real := func(t *device.Texture) {
		if x, ok := (*t).(*scarceTexture); ok {
			*t = x.Texture
		}
	}
	for i := range f.Early {
		real(&f.Early[i].Texture)
	}
	for i := range f.Ops {
		o := &f.Ops[i]
		real(&o.Copy.Dst)
		real(&o.Copy.Src)
		real(&o.Upload.Texture)
		if o.Pass != nil {
			real(&o.Pass.Target)
			for j := range o.Pass.Draws {
				for k := range o.Pass.Draws[j].Textures {
					real(&o.Pass.Draws[j].Textures[k])
				}
			}
		}
	}
}

func (s *scarce) Submit(f *device.Frame) (device.Ticket, error) { s.real(f); return s.Device.Submit(f) }

// When the card's memory is used up, what no frame needs goes, and a frame
// that needs too much fails alone.
func TestScarce(t *testing.T) {
	d := &scarce{Device: open(t), most: 10}
	p := New(d, 1<<22) // too little for a page of pictures
	c := newCanvas(t, p, 100, 100)
	s := gfx.NewSurface(4, 4)
	show := func(n, from int) error {
		begin(t, c)
		c.Clear(gfx.RGB(1, 2, 3))
		c.SaveLayer(0.5, gfx.SrcOver) // a spare texture
		for i := range n {
			cover(s, gfx.RGB(uint8(from+i), 1, 1))
			c.DrawImage(s, gfx.Rect{X: 4 * float64(i), W: 4, H: 4})
		}
		c.Restore()
		_, err := c.End(nil)
		return err
	}
	for i := range 40 {
		if err := show(1, i); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	// What doesn't fit at once is sent off in parts.
	if err := show(20, 100); err != nil || d.dropped != 0 {
		t.Errorf("a frame with 20 pictures: %v; %d frames were given back", err, d.dropped)
	}
	begin(t, c)
	for range 20 { // each needs a texture while those inside it are drawn
		c.SaveLayer(0.5, gfx.SrcOver)
		c.FillRect(gfx.Rect{W: 9, H: 9}, gfx.RGB(1, 1, 1))
	}
	for range 20 {
		c.Restore()
	}
	if _, err := c.End(nil); err == nil || d.dropped != 1 {
		t.Errorf("a frame with 20 layers: %v; %d frames were given back", err, d.dropped)
	}
	if err := show(5, 200); err != nil {
		t.Error("after that:", err)
	}
	c.Close()
	p.Close()
	if len(d.live) != 0 {
		t.Errorf("%d textures are left", len(d.live))
	}
}

// After a frame that failed the canvas has the pixels it had, and none that
// were never drawn.
func TestFailedFrame(t *testing.T) {
	defer hangtest.Scene(t, func() { TestFailedFrame(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	old := newCanvas(t, p, 300, 300) // memory with something in it
	begin(t, old)
	old.Clear(gfx.RGB(255, 0, 255))
	end(t, old)
	read(t, old)
	old.Close()
	c := newCanvas(t, p, 300, 300)
	defer c.Close()
	for i, want := range []gfx.Color{{}, gfx.RGB(9, 9, 9)} {
		begin(t, c)
		c.Clear(gfx.RGB(1, 2, 3))
		c.fail(errors.New("on purpose"))
		if _, err := c.End(nil); err == nil {
			t.Error("no error")
		}
		begin(t, c)
		c.FillRect(gfx.Rect{W: 10, H: 10}, gfx.RGB(7, 7, 7))
		end(t, c)
		got := read(t, c)
		at(t, got, 5, 5, gfx.RGB(7, 7, 7))
		at(t, got, 200, 200, want)
		if i == 0 {
			begin(t, c)
			c.Clear(gfx.RGB(9, 9, 9))
			end(t, c)
		}
	}
	d.Close()
	if c.Begin() == nil {
		t.Error("a frame on a closed device")
	}
	c.Clear(gfx.RGB(1, 2, 3)) // does nothing
	if _, err := c.End(nil); err == nil {
		t.Error("End without a frame")
	}
}

// Where the middles of pixels are on the edges of texels, a picture that is
// turned by a quarter has the pixels of the upright one.
func TestTurned(t *testing.T) {
	defer hangtest.Scene(t, func() { TestTurned(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	const n = 60
	c := newCanvas(t, p, n, n)
	defer c.Close()
	img := newGen(3, n, n).images[2]
	for _, k := range []float64{0.8, 1, 1.25, 1.5, 1.75, 2, 3} {
		paint := gfx.Pattern{Image: img, Nearest: true, RepeatX: true, RepeatY: true}
		want := gfx.NewSurface(n, n)
		want.Scale(k, k)
		want.FillRect(gfx.Rect{W: 100, H: 100}, paint)
		begin(t, c)
		c.Clear(gfx.Color{})
		c.SetTransform(gfx.Affine{B: k, C: -k, E: n})
		c.FillRect(gfx.Rect{W: 100, H: 100}, paint)
		end(t, c)
		got, bad := read(t, c), 0
		for y := range n {
			for x := range n {
				if got.Pixel(n-1-y, x) != want.Pixel(x, y) {
					bad++
				}
			}
		}
		if bad > 0 {
			t.Errorf("scale %v: %d pixels", k, bad)
		}
	}
	// Upright ones at scales and places that aren't exact in binary.
	for i := range 90 {
		r := gfx.Rect{X: float64(i%10) / 10, Y: float64(i/10) / 10, W: 40 * (0.6 + float64(i%9)/10), H: 30 * (0.7 + float64(i%7)/10)}
		want := gfx.NewSurface(n, n)
		begin(t, c)
		for _, x := range []gfx.Canvas{want, c} {
			x.Clear(gfx.Color{})
			x.DrawImage(img, r)
		}
		end(t, c)
		if n, worst := difference(read(t, c), want, 1); n > 0 {
			t.Errorf("%v: %d pixels, %s", r, n, worst)
		}
	}
}

// An LCD mask is painted in grey in a layer.
func TestGreyMask(t *testing.T) {
	defer hangtest.Scene(t, func() { TestGreyMask(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 8, 4)
	defer c.Close()
	m := &gfx.Mask{Pix: []uint8{255, 255, 255, 90, 0, 0, 0, 0, 0, 1, 1, 1}, Stride: 6, W: 2, H: 2, LCD: true}
	begin(t, c)
	c.Clear(gfx.RGB(255, 255, 255))
	c.SaveLayer(1, gfx.SrcOver)
	c.DrawMask(m, 3, 1, gfx.RGB(0, 0, 0))
	c.DrawMask(m, -1, 1, gfx.RGB(0, 0, 0))
	c.Restore()
	end(t, c)
	got := read(t, c)
	at(t, got, 3, 1, gfx.RGB(0, 0, 0))
	at(t, got, 4, 1, gfx.RGB(225, 225, 225))
	at(t, got, 3, 2, gfx.RGB(255, 255, 255))
	at(t, got, 4, 2, gfx.RGB(254, 254, 254))
	at(t, got, 0, 1, gfx.RGB(225, 225, 225))
}

// A frame with too much for the card is sent off in parts, also inside of
// a layer.
func TestLargeFrame(t *testing.T) {
	defer hangtest.Scene(t, func() { TestLargeFrame(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	const n = 1500
	c := newCanvas(t, p, n, n)
	defer c.Close()
	m := &gfx.Mask{Pix: make([]uint8, n*n), Stride: n, W: n, H: n}
	for i := range m.Pix {
		m.Pix[i] = uint8(i % 251 / 8)
	}
	stops := []gfx.Stop{{Color: gfx.RGB(255, 0, 0)}, {Offset: 1, Color: gfx.RGB(0, 0, 255)}}
	paint := gfx.LinearGradient{End: gfx.Pt(n, 0), Stops: stops}
	want := gfx.NewSurface(n, n)
	begin(t, c)
	for _, x := range []gfx.Canvas{want, c} {
		x.Clear(gfx.RGB(1, 2, 3))
		x.SaveLayer(0.5, gfx.SrcOver)
		for range 20 {
			x.DrawMask(m, 0, 0, paint)
		}
		x.Restore()
	}
	if n := c.f.Paints.Len(); n > 20*len(m.Pix)*3/4 {
		t.Errorf("one frame got %d bytes", n)
	}
	end(t, c)
	if n, worst := difference(read(t, c), want, 3); n > 0 {
		t.Errorf("%d pixels, %s", n, worst)
	}
}

// What the shaders have no numbers for is painted by the CPU.
func TestExtremes(t *testing.T) {
	defer hangtest.Scene(t, func() { TestExtremes(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 50, 40)
	defer c.Close()
	limit := 1
	if !d.Info().Software {
		limit = 2 // steep gradients on some cards
	}
	stops := []gfx.Stop{{Color: gfx.RGB(255, 0, 0)}, {Offset: 1, Color: gfx.RGBA(0, 0, 255, 99)}}
	img := newGen(1, 50, 40).images[2]
	all := gfx.Rect{X: 3, Y: 4, W: 41, H: 33}
	for i, f := range []func(c gfx.Canvas){
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.LinearGradient{Start: gfx.Pt(20, 0), End: gfx.Pt(20.0000001, 0), Stops: stops, Dither: true})
		},
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.Pattern{Image: img, Transform: gfx.Scale(1e-9, 1), RepeatX: true, RepeatY: true})
		},
		func(c gfx.Canvas) {
			c.SaveLayer(0.7, gfx.SrcOver)
			c.DrawImage(img, gfx.Rect{X: 1, Y: 2, W: 30, H: 1e-9})
			c.Restore()
		},
		func(c gfx.Canvas) {
			c.Scale(1e-8, 1e-8)
			c.DrawImage(img, gfx.Rect{X: 1e9, Y: 1e9, W: 1e9, H: 1e9})
		},
		func(c gfx.Canvas) {
			c.Scale(1e8, 1e8)
			c.DrawImage(img, gfx.Rect{X: -1, Y: -1, W: 2, H: 2})
		},
		func(c gfx.Canvas) { c.SetTransform(gfx.Affine{}); c.FillRect(all, gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) { c.Scale(math.NaN(), 1); c.FillRect(all, gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) { c.FillRect(gfx.Rect{X: -1e300, Y: -1e300, W: 2e300, H: 2e300}, gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) {
			c.DrawMask(&gfx.Mask{Pix: []uint8{9}, Stride: 1, W: 1, H: 1}, math.MaxInt32, math.MinInt32, gfx.RGB(1, 2, 3))
		},
		func(c gfx.Canvas) { c.ClipPath(nil); c.Clear(gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) { c.ClipPath(new(gfx.Path)); c.Clear(gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) {
			c.ClipRect(gfx.Rect{X: 5, Y: 5})
			c.SaveLayer(1, gfx.Src)
			c.Clear(gfx.RGB(1, 2, 3))
			c.ResetClip()
			c.FillRect(all, gfx.LinearGradient{Stops: stops})
			c.Restore()
		},
		func(c gfx.Canvas) { c.SetBlendMode(gfx.Src); c.FillRect(all, nil) },
		// Shapes without an outline don't even clear.
		func(c gfx.Canvas) {
			c.SetBlendMode(gfx.Src)
			line := new(gfx.Path).MoveTo(5, 5).LineTo(20, 20)
			c.Stroke(line, gfx.StrokeStyle{Width: -1}, gfx.RGB(1, 2, 3))
			c.Stroke(line, gfx.StrokeStyle{Width: math.NaN()}, gfx.RGB(1, 2, 3))
			dot := new(gfx.Path).MoveTo(5, 5).Close()
			c.Fill(dot, gfx.RGB(1, 2, 3))
			c.DrawShadow(dot, gfx.Pt(1, 1), 3, gfx.RGB(1, 2, 3))
			c.FillRect(gfx.Rect{X: 3e9, W: 5, H: 5}, gfx.RGB(1, 2, 3))
			c.SetTransform(gfx.Affine{A: 1})
			c.Stroke(line, gfx.StrokeStyle{Width: 3}, gfx.RGB(1, 2, 3))
		},
		// One that covers no pixel clears.
		func(c gfx.Canvas) {
			c.SetBlendMode(gfx.Src)
			c.Fill(new(gfx.Path).Circle(500, 500, 9), gfx.RGB(1, 2, 3))
		},
		func(c gfx.Canvas) {
			c.SaveFilterLayer(1, gfx.SrcOver, gfx.Filter{gfx.Blur(4)})
			c.DrawImage(img, gfx.Rect{X: -20, Y: -9, W: float64(img.W), H: float64(img.H)})
			c.Restore()
		},
		// Gradients that float32 has no numbers for, or almost.
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.RadialGradient{C0: gfx.Pt(10, 25), C1: gfx.Pt(40, 25), R1: 30.00001, Stops: stops})
		},
		func(c gfx.Canvas) { c.FillRect(all, gfx.Radial(gfx.Pt(20, 20), 1e18, stops...)) },
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.RadialGradient{C0: gfx.Pt(-1e10, 5), C1: gfx.Pt(10, 5), R1: 9, Stops: stops, Dither: true})
		},
		func(c gfx.Canvas) { c.FillRect(all, gfx.Radial(gfx.Pt(20, 20), math.NaN(), stops...)) },
		func(c gfx.Canvas) { c.FillRect(all, gfx.Radial(gfx.Pt(20, 20), math.Inf(1), stops...)) },
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.ConicGradient{Center: gfx.Pt(20, 20), Angle: math.NaN(), Stops: stops})
		},
		func(c gfx.Canvas) {
			c.Scale(1e-40, 1e-40)
			c.FillRect(gfx.Rect{W: 1e42, H: 1e42}, gfx.ConicGradient{Center: gfx.Pt(2e41, 2e41), Stops: stops})
		},
		func(c gfx.Canvas) {
			c.FillRect(all, gfx.LinearGradient{Start: gfx.Pt(10, 0), End: gfx.Pt(20, 5), Stops: stops, Spread: 7})
		},
		// The same colours with and without dither have two tables.
		func(c gfx.Canvas) {
			g := gfx.LinearGradient{End: gfx.Pt(50, 0), Stops: []gfx.Stop{{Color: gfx.RGB(9, 9, 9)}, {Offset: 1, Color: gfx.RGB(99, 9, 9)}}}
			c.FillRect(gfx.Rect{W: 50, H: 20}, g)
			g.Dither = true
			c.FillRect(gfx.Rect{Y: 20, W: 50, H: 20}, g)
		},
		func(c gfx.Canvas) { c.FillRect(all, gfx.RGB(200, 0, 0)); c.Clear(gfx.RGB(1, 2, 3)) },
		func(c gfx.Canvas) { c.Restore(); c.Restore(); c.Fill(nil, gfx.RGB(1, 2, 3)); c.DrawImage(nil, all) },
	} {
		want := gfx.NewSurface(50, 40)
		begin(t, c)
		for _, x := range []gfx.Canvas{want, c} {
			x.Clear(gfx.RGB(90, 80, 70))
			f(x)
		}
		end(t, c)
		if n, worst := difference(read(t, c), want, limit); n > 0 {
			t.Errorf("case %d: %d pixels, %s", i, n, worst)
		}
	}
}

// Layer textures are used again.
func TestLayers(t *testing.T) {
	defer hangtest.Scene(t, func() { TestLayers(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 300, 200)
	defer c.Close()
	for i := range 100 {
		begin(t, c)
		for range 5 {
			c.Save()
			c.ClipRect(gfx.Rect{W: float64(200 + i%50), H: 90})
			c.SaveLayer(0.5, gfx.Multiply)
			c.Clear(gfx.RGB(1, 2, 3))
			c.Restore()
			c.Restore()
		}
		end(t, c)
	}
	if n := len(p.spare); n != 2 {
		t.Errorf("%d textures, want one for the layers and one for what is below", n)
	}
	for range 100 {
		begin(t, c)
		c.Clear(gfx.RGB(1, 2, 3))
		end(t, c)
	}
	if n := len(p.spare); n != 0 {
		t.Errorf("%d textures are kept that nothing uses", n)
	}
	// Layers that are left open are dropped.
	begin(t, c)
	c.SaveLayer(1, gfx.SrcOver)
	c.Clear(gfx.RGB(200, 0, 0))
	end(t, c)
	at(t, read(t, c), 5, 5, gfx.RGB(1, 2, 3))
}

func BenchmarkFrame(b *testing.B) {
	d := open(b)
	b.Log(d.Info().Name)
	const w, h = 1920, 1080
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(b, p, w, h)
	defer c.Close()
	img := newGen(1, w, h).images[3]
	glyph := &gfx.Mask{Pix: bytes.Repeat([]uint8{0, 90, 255, 255, 90, 0}, 20), Stride: 6, W: 6, H: 20}
	lcd := &gfx.Mask{Pix: bytes.Repeat([]uint8{0, 90, 255}, 120), Stride: 18, W: 6, H: 20, LCD: true}
	var line, card gfx.Path
	line.MoveTo(0, 0)
	for x := range w / 4 {
		line.LineTo(float64(x*4), 500+300*math.Sin(float64(x)/9))
	}
	card.RoundRect(gfx.Rect{X: 100, Y: 100, W: 1700, H: 900}, 16)
	for _, x := range []struct {
		name string
		draw func()
	}{
		{"clear", func() {}},
		{"card", func() { c.Fill(&card, gfx.RGB(250, 250, 250)) }},
		{"line", func() { c.Stroke(&line, gfx.StrokeStyle{Width: 3}, gfx.RGB(250, 0, 0)) }},
		{"text", func() {
			for y := range 50 {
				for x := range 200 {
					c.DrawMask(glyph, x*9, y*21, gfx.RGB(0, 0, 0))
				}
			}
		}},
		{"lcd text", func() {
			c.Opaque = true
			for y := range 50 {
				for x := range 200 {
					c.DrawMask(lcd, x*9, y*21, gfx.RGB(0, 0, 0))
				}
			}
		}},
		{"images", func() {
			for i := range 200 {
				c.DrawImage(img, gfx.Rect{X: float64(i * 9), Y: float64(i * 5), W: 90, H: 70})
			}
		}},
		{"gradient", func() {
			c.FillRect(gfx.Rect{W: w, H: h}, gfx.LinearGradient{End: gfx.Pt(w, h), Stops: []gfx.Stop{{}, {Offset: 1, Color: gfx.RGB(9, 99, 199)}}})
		}},
		{"layers", func() {
			for i := range 10 {
				c.Save()
				c.ClipRect(gfx.Rect{X: float64(i * 50), W: 300, H: 300})
				c.SaveLayer(0.5, gfx.SrcOver)
				c.Fill(&card, gfx.RGB(250, 250, 250))
				c.Restore()
				c.Restore()
			}
		}},
	} {
		b.Run(x.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				begin(b, c)
				c.Clear(gfx.RGB(200, 200, 200))
				x.draw()
				k, err := c.End(nil)
				if err != nil {
					b.Fatal(err)
				}
				k.Wait(time.Minute)
			}
		})
	}
}

// Two canvases with a frame open at the same time don't draw on each
// other's layers, whichever part of a frame is sent off first.
func TestSpareLayers(t *testing.T) {
	defer hangtest.Scene(t, func() { TestSpareLayers(t) })()
	p := New(open(t), 1<<20)
	defer p.Close()
	a, b := newCanvas(t, p, 70, 70), newCanvas(t, p, 70, 70)
	defer a.Close()
	defer b.Close()
	red, green := gfx.RGB(255, 0, 0), gfx.RGB(0, 255, 0)
	layer := func(c *Canvas, col gfx.Color, inside bool) {
		c.SaveLayer(1, gfx.SrcOver)
		c.FillRect(gfx.Rect{W: 70, H: 70}, col)
		if inside {
			c.flush()
		}
		c.Restore()
	}
	for _, first := range []bool{true, false} {
		begin(t, a)
		begin(t, b)
		layer(a, red, first) // its texture is spare then
		layer(b, green, !first)
		if first {
			end(t, b)
			end(t, a)
		} else {
			end(t, a)
			end(t, b)
		}
		at(t, read(t, a), 35, 35, red)
		at(t, read(t, b), 35, 35, green)
	}
	// Later frames take turns with the same ones.
	for range 4 {
		for _, c := range []*Canvas{a, b} {
			begin(t, c)
			layer(c, red, false)
			end(t, c)
		}
	}
	if n := len(p.spare); n > 2 {
		t.Errorf("%d spare textures", n)
	}
}
