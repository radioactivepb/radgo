package paint

import (
	"errors"
	"image"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// budget is a device with so many bytes for textures.
type budget struct {
	device.Device
	left int
	made int // textures
	live map[device.Texture]bool
}

func newBudget(t testing.TB, n int) *budget {
	return &budget{Device: open(t).(*noRead).Device, left: n, live: map[device.Texture]bool{}}
}

type budgetTexture struct {
	device.Texture
	b *budget
}

func bytesOf(t device.Texture) int { return max(area(t)*t.Format().Size(), leastSize) }

func (b *budget) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	if n := max(w*h*f.Size(), leastSize); n > b.left {
		return nil, errors.New("no memory")
	}
	t, err := b.Device.NewTexture(f, w, h, target)
	if err != nil {
		return nil, err
	}
	b.left -= bytesOf(t)
	b.made++
	x := &budgetTexture{t, b}
	b.live[x] = true
	return x, nil
}

func (t *budgetTexture) Free() {
	if t.b.live[t] {
		delete(t.b.live, t)
		t.b.left += bytesOf(t.Texture)
	}
	t.Texture.Free()
}

func (b *budget) Submit(f *device.Frame) (device.Ticket, error) {
	real := func(t *device.Texture) {
		if x, ok := (*t).(*budgetTexture); ok {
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
	return b.Device.Submit(f)
}

func (b *budget) pixels(t testing.TB, c *Canvas) *gfx.Surface {
	t.Helper()
	s := gfx.NewSurface(c.size.X, c.size.Y)
	if err := b.Device.Read(c.Texture().(*budgetTexture).Texture, image.Rectangle{Max: c.size}, s.Pix, s.Stride); err != nil {
		t.Fatal(err)
	}
	return s
}

// A kept shadow is the first thing in a layer, and the frame has to be sent
// off to get memory for the layer. The shadow must not go with the rest.
func TestShadowScarce(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowScarce(t) })()
	const kB = 1 << 10
	b := newBudget(t, 600*kB)
	p := New(b, 1<<30)
	defer p.Close()
	c := newCanvas(t, p, 200, 200) // 160 kB
	defer c.Close()
	img := gfx.NewSurface(200, 200)
	cover(img, gfx.RGB(9, 99, 199))
	path := new(gfx.Path).RoundRect(gfx.Rect{X: 60, Y: 60, W: 30, H: 30}, 5)
	shadow := func(x gfx.Canvas) { x.DrawShadow(path, gfx.Pt(2, 3), 8, gfx.RGB(0, 0, 0)) }
	scene := func(x gfx.Canvas) {
		x.DrawImage(img, gfx.Rect{W: 200, H: 200}) // 160 kB
		x.SaveLayer(0.5, gfx.SrcOver)              // 256 kB
		shadow(x)
		x.Restore()
	}
	for i := range 4 {
		want := gfx.NewSurface(200, 200)
		begin(t, c)
		shadow(c) // it is made and kept, 64 kB
		if _, err := c.End(nil); err != nil {
			t.Fatal(err)
		}
		begin(t, c)
		scene(c)
		scene(want)
		if _, err := c.End(nil); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
		if n, worst := difference(b.pixels(t, c), want, 4); n > 0 {
			t.Errorf("frame %d: %d pixels, %s", i, n, worst)
		}
	}
}

// The frame can do without keeping a shadow, so that takes no picture away.
func TestKeepEvicts(t *testing.T) {
	defer hangtest.Scene(t, func() { TestKeepEvicts(t) })()
	const kB = 1 << 10
	b := newBudget(t, (160+160+3*64+32)*kB) // canvas, picture, the blur's three textures
	p := New(b, 1<<30)
	defer p.Close()
	c := newCanvas(t, p, 200, 200)
	defer c.Close()
	img := gfx.NewSurface(200, 200)
	path := new(gfx.Path).RoundRect(gfx.Rect{X: 60, Y: 60, W: 30, H: 30}, 5)
	begin(t, c)
	c.DrawImage(img, gfx.Rect{W: 200, H: 200})
	end(t, c)
	if len(p.pictures) != 1 {
		t.Fatal("not kept")
	}
	begin(t, c)
	c.DrawShadow(path, gfx.Pt(2, 3), 8, gfx.RGB(0, 0, 0))
	end(t, c)
	n := 0
	for k := range p.pictures {
		if k.sigma == 0 {
			n++
		}
	}
	if n != 1 {
		t.Error("the picture was evicted to keep a shadow")
	}
}

// Memory comes back also when the frames of two canvases always overlap.
func TestOverlap(t *testing.T) {
	defer hangtest.Scene(t, func() { TestOverlap(t) })()
	b := newBudget(t, 1<<30)
	p := New(b, 1<<20)
	defer p.Close()
	c := [2]*Canvas{newCanvas(t, p, 20, 20), newCanvas(t, p, 20, 20)}
	img := gfx.NewSurface(10, 10)
	begin(t, c[1])
	for i := range 600 {
		x := c[i%2]
		begin(t, x)
		cover(img, gfx.RGB(uint8(i), uint8(i>>8), 1))
		x.DrawImage(img, gfx.Rect{W: 10, H: 10})
		end(t, c[1-i%2])
	}
	if len(b.live) > 50 || len(p.dead) > 50 {
		t.Errorf("%d textures live, %d wait to be freed, CacheBytes %d", len(b.live), len(p.dead), p.CacheBytes())
	}
	for _, x := range c {
		x.End(nil)
		x.Close()
	}
}

// Shadows that are no longer drawn go, also when every frame is sent off in
// between.
func TestShadowAge(t *testing.T) {
	defer hangtest.Scene(t, func() { TestShadowAge(t) })()
	p := New(open(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 90, 90)
	defer c.Close()
	begin(t, c)
	c.DrawShadow(new(gfx.Path).Rect(gfx.Rect{X: 9, Y: 9, W: 30, H: 30}), gfx.Pt(1, 1), 9, gfx.RGB(0, 0, 0))
	end(t, c)
	for range 100 {
		begin(t, c)
		c.flush()
		end(t, c)
	}
	if len(p.pictures) != 0 {
		t.Error("a shadow that wasn't drawn for 100 frames is still kept")
	}
}

// The passes of filters count towards the limit of draws in a frame.
func TestFilterDraws(t *testing.T) {
	defer hangtest.Scene(t, func() { TestFilterDraws(t) })()
	p := New(open(t), 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 64, 64)
	defer c.Close()
	begin(t, c)
	c.Clear(gfx.RGB(200, 100, 50))
	for i := range 20 {
		c.BackdropFilter(new(gfx.Path).Rect(gfx.Rect{X: float64(i), W: 4, H: 4}), gfx.Filter{gfx.Blur(1), gfx.Grayscale(1), gfx.Blur(2)})
	}
	n := 0
	for _, o := range c.f.Ops {
		if o.Pass != nil {
			n += len(o.Pass.Draws)
		}
	}
	if c.draws < n || n < 100 {
		t.Errorf("%d draws are counted as %d", n, c.draws)
	}
	end(t, c)
}

// leaf draws a new picture of 200 x 200 pixels, 160 kB, in each of n frames.
func leaf(t *testing.T, b *budget, c *Canvas, n int) (last *gfx.Surface) {
	t.Helper()
	for i := range n {
		s := gfx.NewSurface(200, 200)
		cover(s, gfx.RGB(uint8(i), uint8(i>>8), 77))
		begin(t, c)
		c.DrawImage(s, gfx.Rect{W: 200, H: 200})
		end(t, c)
		if n, worst := difference(b.pixels(t, c), s, 0); n > 0 {
			t.Fatalf("picture %d: %d pixels, %s", i, n, worst)
		}
		last = s
	}
	return last
}

// Pictures of one size that follow each other use the same textures again
// when the limit is reached.
func TestPicturesReuse(t *testing.T) {
	defer hangtest.Scene(t, func() { TestPicturesReuse(t) })()
	b := newBudget(t, 1<<30)
	p := New(b, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 200, 200)
	defer c.Close()
	leaf(t, b, c, 100)
	const fit = 1<<20/(200*200*4) + 1 // and the canvas
	if b.made > fit {
		t.Errorf("%d textures made for 100 pictures, want %d", b.made, fit)
	}
	if n := p.CacheBytes(); n > 1<<20 || n < 1<<20*3/4 {
		t.Errorf("%d bytes are kept", n)
	}
}

// What wasn't drawn for a while goes without another frame, but for the last
// pictures.
func TestPicturesRest(t *testing.T) {
	defer hangtest.Scene(t, func() { TestPicturesRest(t) })()
	b := newBudget(t, 1<<30)
	p := New(b, 1<<20)
	p.restIn = 50 * time.Millisecond
	defer p.Close()
	c := newCanvas(t, p, 200, 200)
	defer c.Close()
	last := leaf(t, b, c, 6)
	for end := time.Now().Add(10 * time.Second); p.CacheBytes() > 1<<20/restShare; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d bytes are still kept", p.CacheBytes())
		}
	}
	p.mu.Lock()
	live := len(b.live)
	p.mu.Unlock()
	if live != 2 {
		t.Errorf("%d textures live, want the canvas and one picture", live)
	}
	made := b.made
	begin(t, c)
	c.DrawImage(last, gfx.Rect{W: 200, H: 200})
	end(t, c)
	if b.made != made {
		t.Error("the last picture had gone too")
	}
	if n, worst := difference(b.pixels(t, c), last, 0); n > 0 {
		t.Errorf("%d pixels, %s", n, worst)
	}
}

// A picture that is larger than what is kept at rest stays if it was drawn
// last: a window may show only that.
func TestLargePictureRests(t *testing.T) {
	defer hangtest.Scene(t, func() { TestLargePictureRests(t) })()
	b := newBudget(t, 1<<30)
	p := New(b, 1<<20)
	p.restIn = 20 * time.Millisecond
	defer p.Close()
	c := newCanvas(t, p, 200, 200)
	defer c.Close()
	leaf(t, b, c, 2)
	s := gfx.NewSurface(400, 400) // 640 kB
	cover(s, gfx.RGB(1, 2, 3))
	draw := func() {
		begin(t, c)
		c.DrawImage(s, gfx.Rect{W: 400, H: 400})
		end(t, c)
	}
	draw()
	for end := time.Now().Add(10 * time.Second); p.CacheBytes() > 640_000; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the other pictures are still kept")
		}
	}
	time.Sleep(5 * p.restIn)
	made := b.made
	if draw(); b.made != made {
		t.Error("the picture had gone")
	}
	// Nothing else can go, so the program can sleep until the next frame.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		p.mu.Lock()
		resting := p.resting != nil
		p.mu.Unlock()
		if !resting {
			break
		}
		if time.Now().After(end) {
			t.Fatal("it keeps looking")
		}
	}
}

// A texture is taken for another picture while the card may not have drawn the
// frame that still needs the old one.
func TestReuseInFlight(t *testing.T) {
	defer hangtest.Scene(t, func() { TestReuseInFlight(t) })()
	b := newBudget(t, 1<<30)
	p := New(b, 1<<20)
	defer p.Close()
	x, y := newCanvas(t, p, 200, 200), newCanvas(t, p, 200, 200)
	defer x.Close()
	defer y.Close()
	picture := func(i int) *gfx.Surface {
		s := gfx.NewSurface(200, 200)
		cover(s, gfx.RGB(uint8(i), 50, 77))
		return s
	}
	draw := func(c *Canvas, s *gfx.Surface, times int) {
		begin(t, c)
		for range times {
			c.DrawImage(s, gfx.Rect{W: 200, H: 200})
		}
		end(t, c)
	}
	const most = 1 << 20 / (200 * 200 * 4)
	for round := range 20 {
		first := picture(10 * round)
		draw(x, first, 200) // the card has something to do
		made := b.made
		for i := range most {
			draw(y, picture(10*round+1+i), 1)
		}
		if round > 0 && b.made != made {
			t.Fatal("no texture was used again")
		}
		if n, worst := difference(b.pixels(t, x), first, 0); n > 0 {
			t.Fatalf("round %d: %d pixels of the old picture, %s", round, n, worst)
		}
		if n, worst := difference(b.pixels(t, y), picture(10*round+most), 0); n > 0 {
			t.Fatalf("round %d: %d pixels of the new one, %s", round, n, worst)
		}
	}
}
