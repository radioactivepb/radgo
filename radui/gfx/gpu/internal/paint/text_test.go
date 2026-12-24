//go:build linux && (amd64 || arm64)

package paint

import (
	"errors"
	"image"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// font returns n different masks of the size of small glyphs.
func font(n int, lcd bool) []*gfx.Mask {
	r := rand.New(rand.NewPCG(1, 2))
	var out []*gfx.Mask
	for range n {
		m := &gfx.Mask{W: 5 + r.IntN(4), H: 9 + r.IntN(6), LCD: lcd}
		m.Stride = m.W
		if lcd {
			m.Stride *= 3
		}
		m.Pix = make([]uint8, m.Stride*m.H)
		for i := range m.Pix {
			m.Pix[i] = uint8(min(max(r.IntN(400)-72, 0), 255))
		}
		out = append(out, m)
	}
	return out
}

// textPage draws 40,000 small glyphs on a 4K window.
func textPage(c *Canvas, glyphs []*gfx.Mask) {
	for y := range 100 {
		for x := range 400 {
			c.DrawMask(glyphs[(x*7+y*13)%len(glyphs)], x*9+2, y*21+2, gfx.RGB(20, 20, 20))
		}
	}
}

func BenchmarkText4K(b *testing.B) {
	d := open(b)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(b, p, 3840, 2160)
	defer c.Close()
	for _, x := range []struct {
		name string
		lcd  bool
	}{{"grey", false}, {"lcd", true}} {
		glyphs := font(90, x.lcd)
		c.Opaque = x.lcd
		b.Run(x.name, func(b *testing.B) {
			b.ReportAllocs()
			var cpu time.Duration
			sent := 0
			for range b.N {
				begin(b, c)
				c.Clear(gfx.RGB(250, 250, 250))
				t := time.Now()
				textPage(c, glyphs)
				cpu += time.Since(t)
				sent = c.f.Paints.Len() + c.f.Instances.Len() + c.f.Texels.Len()
				k, err := c.End(nil)
				if err != nil {
					b.Fatal(err)
				}
				k.Wait(time.Minute)
			}
			b.ReportMetric(float64(cpu.Microseconds())/float64(b.N)/1000, "draw-ms/op")
			b.ReportMetric(float64(sent)/1000, "kB-sent/op")
		})
	}
}

// same fails if the canvas differs from the Surface by more than a level.
func same(t *testing.T, c *Canvas, want *gfx.Surface) {
	t.Helper()
	if n, worst := difference(read(t, c), want, 1); n > 0 {
		t.Errorf("%d pixels, %s", n, worst)
	}
}

// both draws f on the canvas, in a frame, and on want.
func both(t *testing.T, c *Canvas, want *gfx.Surface, f func(gfx.Canvas)) {
	t.Helper()
	for _, x := range []gfx.Canvas{want, c} {
		x.Save()
	}
	begin(t, c)
	f(want)
	f(c)
	want.Restore()
	c.Restore()
	end(t, c)
}

// scatter draws n masks at random places, through clips and with random
// colours and opacities.
func scatter(x gfx.Canvas, seed uint64, n int, glyphs []*gfx.Mask) {
	r := rand.New(rand.NewPCG(seed, 3))
	w, h := x.Size()
	col := func() gfx.Color {
		c := gfx.RGB(uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)))
		if r.IntN(3) == 0 {
			c.A = uint8(r.IntN(256))
		}
		return c
	}
	x.Save()
	for i := range n {
		if i%20 == 0 {
			x.Restore()
			x.Save()
			switch r.IntN(5) {
			case 1: // cuts glyphs on all sides
				x.ClipRect(gfx.Rect{X: float64(r.IntN(w)), Y: float64(r.IntN(h)), W: float64(r.IntN(w)), H: float64(r.IntN(h))})
			case 2:
				x.ClipPath(new(gfx.Path).Circle(float64(r.IntN(w)), float64(r.IntN(h)), float64(10+r.IntN(w))))
			case 3:
				x.SetAlpha(r.Float64())
			}
		}
		x.DrawMask(glyphs[r.IntN(len(glyphs))], r.IntN(w+10)-5, r.IntN(h+10)-5, col())
	}
	x.Restore()
}

// padded returns the masks with unused bytes after each row.
func padded(masks []*gfx.Mask) []*gfx.Mask {
	var out []*gfx.Mask
	for i, m := range masks {
		n := m.Stride + i%3
		x := &gfx.Mask{Pix: make([]uint8, n*m.H), Stride: n, W: m.W, H: m.H, X: i%5 - 2, Y: -(i % 4), LCD: m.LCD}
		for y := range m.H {
			copy(x.Pix[y*n:], m.Pix[y*m.Stride:][:m.Stride])
		}
		out = append(out, x)
	}
	return out
}

// glyphsOf returns grey and LCD masks, others for each seed.
func glyphsOf(seed int) []*gfx.Mask {
	out := padded(append(font(30, false), font(30, true)...))
	for _, m := range out {
		for i := range m.Pix {
			m.Pix[i] ^= uint8(seed * 37)
		}
	}
	return out
}

// Masks look as on a Surface, from the atlas and past it, LCD ones in
// colour.
func TestText(t *testing.T) {
	const w, h = 160, 120
	d := open(t)
	if !d.Info().DualSource {
		t.Fatal("the software driver blends by two sources")
	}
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	c.Opaque = true
	glyphs := glyphsOf(0)
	want := gfx.NewSurface(w, h)
	for seed := range uint64(30) {
		both(t, c, want, func(x gfx.Canvas) {
			x.Clear(gfx.RGB(uint8(seed*40), 200, 90))
			scatter(x, seed, 300, glyphs)
		})
		same(t, c, want)
		if t.Failed() {
			t.Fatal("seed", seed)
		}
	}
	if len(p.masks) < 50 || len(p.coverage.pages) != 1 {
		t.Errorf("%d masks on %d pages", len(p.masks), len(p.coverage.pages))
	}
}

// LCD text is in colour only where it can be, and LCDText says where.
func TestLCDText(t *testing.T) {
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 20, 10)
	defer c.Close()
	m := &gfx.Mask{Pix: []uint8{255, 0, 0, 0, 255, 0}, Stride: 6, W: 2, H: 1, LCD: true}
	white, black := gfx.RGB(255, 255, 255), gfx.RGB(0, 0, 0)
	coloured, gray := gfx.RGB(0, 255, 255), gfx.RGB(170, 170, 170)
	for _, x := range []struct {
		name  string
		set   func()
		lcd   bool
		first gfx.Color
	}{
		{"opaque", func() {}, true, coloured},
		{"faded", func() { c.SetAlpha(1) }, true, coloured},
		{"clip path", func() { c.ClipPath(new(gfx.Path).Circle(1, 1, 20)) }, true, coloured},
		{"layer", func() { c.SaveLayer(1, gfx.SrcOver) }, false, gray},
		{"mode", func() { c.SetBlendMode(gfx.SrcAtop) }, false, gray},
		{"translucent window", func() { c.Opaque = false }, false, gray},
	} {
		for range 3 { // past the atlas, into it and out of it
			c.Opaque = true
			begin(t, c)
			c.Clear(white)
			c.Save()
			x.set()
			if got := c.LCDText(); got != x.lcd {
				t.Errorf("%s: LCDText = %v", x.name, got)
			}
			c.DrawMask(m, 0, 0, black)
			for range len(c.stack) {
				c.Restore()
			}
			end(t, c)
			at(t, read(t, c), 0, 0, x.first)
		}
	}
}

// oneSource is a card whose shaders can't give an alpha per channel.
type oneSource struct{ device.Device }

func (d oneSource) Info() device.Info {
	i := d.Device.Info()
	i.DualSource = false
	return i
}

func TestLCDWithoutDualSource(t *testing.T) {
	p := New(oneSource{open(t)}, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 4, 1)
	defer c.Close()
	c.Opaque = true
	m := &gfx.Mask{Pix: []uint8{255, 0, 0}, Stride: 3, W: 1, H: 1, LCD: true}
	begin(t, c)
	c.Clear(gfx.RGB(255, 255, 255))
	if c.LCDText() {
		t.Error("LCDText")
	}
	c.DrawMask(m, 0, 0, gfx.RGB(0, 0, 0))
	end(t, c)
	at(t, read(t, c), 0, 0, gfx.RGB(170, 170, 170))
}

// drawsOf returns how many draws the open pass has.
func drawsOf(c *Canvas) int { return len(c.pass.Draws) }

// A page of text is one draw, and costs no allocations once it is in the
// atlas.
func TestOneDraw(t *testing.T) {
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 400, 300)
	defer c.Close()
	for _, lcd := range []bool{false, true} {
		c.Opaque = true
		glyphs := font(40, lcd)
		n := 0
		text := func() {
			begin(t, c)
			c.Clear(gfx.RGB(255, 255, 255))
			for i := range n {
				c.DrawMask(glyphs[i%len(glyphs)], i%40*9, i/40%14*20, gfx.RGB(0, 0, 0))
			}
			if got := drawsOf(c); got != 1 {
				t.Errorf("LCD %v: %d draws", lcd, got)
			}
			end(t, c)
		}
		n = 2000
		for range 3 {
			text()
		}
		many := testing.AllocsPerRun(20, text)
		n = 100
		if few := testing.AllocsPerRun(20, text); many > few+1 {
			t.Errorf("LCD %v: %v allocations for 2000 glyphs, %v for 100", lcd, many, few)
		}
	}
}

// A mask that is drawn once stays off the atlas, and one that changes is
// drawn as it is.
func TestMaskChanges(t *testing.T) {
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 40, 10)
	defer c.Close()
	m := &gfx.Mask{Pix: make([]uint8, 100), Stride: 10, W: 10, H: 10}
	red := gfx.RGB(255, 0, 0)
	begin(t, c)
	for i := range m.Pix {
		m.Pix[i] = 255
	}
	c.DrawMask(m, 0, 0, red)
	if len(p.masks) != 0 || len(p.coverage.pages) != 0 {
		t.Error("a mask that was drawn once is in the atlas")
	}
	c.DrawMask(m, 10, 0, red)
	clear(m.Pix[:50])
	c.DrawMask(m, 20, 0, red)
	c.DrawMask(m, 30, 0, red)
	end(t, c)
	got := read(t, c)
	for x, k := range []gfx.Color{red, red, {}, {}} {
		at(t, got, x*10+5, 2, k)
		at(t, got, x*10+5, 7, red)
	}
	if len(p.masks) != 2 {
		t.Errorf("%d masks in the atlas, want 2", len(p.masks))
	}
	// Large ones don't go there.
	big := &gfx.Mask{Pix: make([]uint8, 257*2), Stride: 257, W: 257, H: 2}
	begin(t, c)
	for range 3 {
		c.DrawMask(big, 0, 0, red)
	}
	end(t, c)
	if len(p.masks) != 2 {
		t.Error("a large mask is in the atlas")
	}
}

// When the pages are full, those that no open frame uses are emptied, and
// what doesn't fit is drawn without them.
func TestAtlasFull(t *testing.T) {
	const w, h = 160, 120
	d := open(t)
	p := New(d, 1<<26)
	p.side = 48
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	c.Opaque = true
	want := gfx.NewSurface(w, h)
	for i := range 12 {
		// Each frame needs more than half of the room, and the fourth
		// more than all of it.
		glyphs := glyphsOf(i % 4)
		both(t, c, want, func(x gfx.Canvas) {
			x.Clear(gfx.RGB(250, 250, 250))
			for range 3 {
				for j, m := range glyphs {
					x.DrawMask(m, j%16*10, j/16*15%h, gfx.RGB(0, 0, 0))
				}
			}
		})
		same(t, c, want)
		if len(p.coverage.pages) > 4 {
			t.Fatalf("%d pages", len(p.coverage.pages))
		}
		if t.Failed() {
			t.Fatal("frame", i)
		}
	}
	// New masks still get a place after all that.
	m := font(1, false)[0]
	m.Pix[0] = 1
	begin(t, c)
	c.DrawMask(m, 0, 0, gfx.RGB(0, 0, 0))
	c.DrawMask(m, 0, 0, gfx.RGB(0, 0, 0))
	if len(c.added) != 1 {
		t.Error("no place for a new mask")
	}
	end(t, c)
}

// Canvases that are drawn at once share the atlases, whichever of the
// frames is sent off first, or never.
func TestAtlasShared(t *testing.T) {
	d := open(t)
	p := New(d, 1<<26)
	p.side = 32 // little room, so that pages are emptied
	defer p.Close()
	a, b := newCanvas(t, p, 60, 30), newCanvas(t, p, 60, 30)
	defer a.Close()
	defer b.Close()
	img := gfx.NewSurface(9, 9)
	for i := range 40 {
		glyphs := font(10+i, false)[i:]
		cover(img, gfx.RGB(uint8(i), 100, 200))
		draw := func(x gfx.Canvas) {
			for range 2 {
				for j, m := range glyphs[:8] {
					x.DrawMask(m, j*7, 0, gfx.RGB(0, 0, 0))
				}
			}
			x.DrawImage(img, gfx.Rect{Y: 20, W: 9, H: 9})
		}
		want := gfx.NewSurface(60, 30)
		draw(want)
		begin(t, a)
		begin(t, b)
		a.Clear(gfx.Color{})
		b.Clear(gfx.Color{})
		draw(a)
		draw(b)
		fails := i%3 == 1
		if fails {
			a.fail(errors.New("on purpose"))
		}
		if i%2 == 0 {
			end(t, b)
		}
		if _, err := a.End(nil); (err != nil) != fails {
			t.Fatal(err)
		}
		if i%2 != 0 {
			end(t, b)
		}
		same(t, b, want)
		if !fails {
			same(t, a, want)
		}
		// Whatever stayed in the atlas is right.
		begin(t, a)
		a.Clear(gfx.Color{})
		draw(a)
		end(t, a)
		same(t, a, want)
		if t.Failed() {
			t.Fatal("round", i)
		}
	}
}

// A frame that failed leaves nothing in the atlas that isn't there.
func TestAtlasFailed(t *testing.T) {
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 20, 20)
	defer c.Close()
	m := font(1, false)[0]
	img := gfx.NewSurface(9, 9)
	cover(img, gfx.RGB(1, 2, 3))
	begin(t, c)
	c.DrawMask(m, 0, 0, gfx.RGB(0, 0, 0))
	c.DrawMask(m, 0, 0, gfx.RGB(0, 0, 0))
	c.DrawImage(img, gfx.Rect{W: 9, H: 9})
	if len(p.masks) != 1 || len(p.pictures) != 1 || len(p.colours.pages) != 1 {
		t.Fatalf("%d masks, %d pictures", len(p.masks), len(p.pictures))
	}
	c.fail(errors.New("on purpose"))
	if _, err := c.End(nil); err == nil {
		t.Fatal("no error")
	}
	if len(p.masks) != 0 || len(p.pictures) != 0 || len(p.dead) != 0 {
		t.Errorf("%d masks, %d pictures, %d textures to be freed", len(p.masks), len(p.pictures), len(p.dead))
	}
}

// Small pictures share pages, and are copied, scaled and tiled from them as
// a Surface does it.
func TestColourAtlas(t *testing.T) {
	const w, h = 200, 150
	d := open(t)
	p := New(d, 1<<20)
	p.side = 256 // 256 KiB a page
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	r := rand.New(rand.NewPCG(4, 4))
	var images []*gfx.Surface
	for range 60 {
		s := gfx.NewSurface(1+r.IntN(128), 1+r.IntN(128))
		for i := range s.Pix {
			s.Pix[i] = uint8(r.IntN(256))
			if i%4 == 3 {
				for k := range 3 {
					s.Pix[i-k-1] = min(s.Pix[i-k-1], s.Pix[i])
				}
			}
		}
		images = append(images, s)
	}
	want := gfx.NewSurface(w, h)
	for i := range 40 {
		both(t, c, want, func(x gfx.Canvas) {
			x.Clear(gfx.RGB(10, 20, 30))
			for j := range 3 + i%5*3 {
				s := images[(i*7+j)%len(images)]
				sw, sh := float64(s.W), float64(s.H)
				px, py := float64(j*23%w-20), float64(j*17%h-20)
				switch j % 4 {
				case 0: // Blit
					x.DrawImage(s, gfx.Rect{X: px, Y: py, W: sw, H: sh})
				case 1: // Grid
					x.DrawImage(s, gfx.Rect{X: px, Y: py, W: sw*1.5 + 0.25, H: sh*2.5 + 0.5})
					x.FillRect(gfx.Rect{X: py, Y: px, W: 90, H: 70}, gfx.Pattern{Image: s, RepeatX: true, Transform: gfx.Scale(0.7, 0.4)})
				case 2: // Sample, tiled
					x.FillRect(gfx.Rect{X: px, Y: py, W: 100, H: 80}, gfx.Pattern{Image: s, RepeatX: j%8 == 2, RepeatY: true,
						Nearest: i%2 == 0, Transform: gfx.Rotate(0.3).Then(gfx.Translate(px, py))})
				default: // Sample, clamped at the edges
					x.Save()
					x.Translate(px+40, py+30)
					x.Rotate(0.4)
					x.DrawImage(s, gfx.Rect{W: sw * 1.3, H: sh * 1.3})
					x.Restore()
				}
			}
		})
		if n, worst := difference(read(t, c), want, 2); n > 3 {
			t.Fatalf("frame %d: %d pixels, %s", i, n, worst)
		}
		if p.size > 1<<20 || len(p.colours.pages) > 2 {
			t.Fatalf("frame %d: %d bytes on %d pages", i, p.size, len(p.colours.pages))
		}
	}
	if len(p.colours.pages) == 0 {
		t.Error("no pages")
	}
}

func (s *scarce) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	if x, ok := t.(*scarceTexture); ok {
		t = x.Texture
	}
	return s.Device.Read(t, r, pix, stride)
}

// Without memory for pages text is drawn as before, and Close frees what
// there is.
func TestAtlasScarce(t *testing.T) {
	d := &scarce{Device: open(t), most: 1} // the canvas
	p := New(d, 1<<30)
	c := newCanvas(t, p, 40, 20)
	m := font(1, false)[0]
	img := gfx.NewSurface(9, 9)
	want := gfx.NewSurface(40, 20)
	text := func(x gfx.Canvas) {
		for i := range 4 {
			x.DrawMask(m, i*9, 0, gfx.RGB(200, 0, 0))
		}
	}
	both(t, c, want, text)
	same(t, c, want)
	d.most = 3
	both(t, c, want, func(x gfx.Canvas) { text(x); x.DrawImage(img, gfx.Rect{Y: 10, W: 9, H: 9}) })
	same(t, c, want)
	if len(d.live) != 3 {
		t.Errorf("%d textures, want the canvas and two pages", len(d.live))
	}
	c.Close()
	p.Close()
	if len(d.live) != 0 || p.size != 0 {
		t.Errorf("%d textures and %d bytes are left", len(d.live), p.size)
	}
}
