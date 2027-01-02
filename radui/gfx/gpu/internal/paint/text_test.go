package paint

import (
	"errors"
	"image"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
	"git.radon.win/radon/radgo/radui/internal/testfont"
	"git.radon.win/radon/radgo/radui/text"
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
		name        string
		lcd, opaque bool
	}{{"grey", false, true}, {"lcd", true, true}, {"translucent", true, false}} {
		glyphs := font(90, x.lcd)
		c.Opaque = x.opaque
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

// twice draws f on the canvas, in a frame, and on want.
func twice(t *testing.T, c *Canvas, want *gfx.Surface, f func(gfx.Canvas)) {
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
	defer hangtest.Scene(t, func() { TestText(t) })()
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
		twice(t, c, want, func(x gfx.Canvas) {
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
	defer hangtest.Scene(t, func() { TestLCDText(t) })()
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
		lcd   bool // what LCDText says
		first gfx.Color
	}{
		{"opaque", func() {}, true, coloured},
		{"faded", func() { c.SetAlpha(1) }, true, coloured},
		{"clip path", func() { c.ClipPath(new(gfx.Path).Circle(1, 1, 20)) }, true, coloured},
		{"layer", func() { c.SaveLayer(1, gfx.SrcOver) }, true, gray},
		{"mode", func() { c.SetBlendMode(gfx.SrcAtop) }, true, gray},
		{"translucent window", func() { c.Opaque = false }, true, gray}, // it doesn't know of the white
		{"opaque part", func() { c.Opaque = false; c.Clear(white) }, true, coloured},
		{"no longer opaque", func() {
			c.Opaque = false
			c.Clear(white)
			c.Opaque = true
			c.FillRect(gfx.Rect{W: 1, H: 1}, white)
			c.Opaque = false
		}, true, gray}, // it lost track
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
	defer hangtest.Scene(t, func() { TestLCDWithoutDualSource(t) })()
	p := New(&noRead{oneSource{open(t).(*noRead).Device}, t}, 1<<26)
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
		// Some more are for buffers that the card still holds on a busy
		// machine; one for each glyph would be 1900 more.
		if few := testing.AllocsPerRun(20, text); many > few+20 {
			t.Errorf("LCD %v: %v allocations for 2000 glyphs, %v for 100", lcd, many, few)
		}
	}
}

// A mask that is drawn once stays off the atlas, and one that changes is
// drawn as it is.
func TestMaskChanges(t *testing.T) {
	defer hangtest.Scene(t, func() { TestMaskChanges(t) })()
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
	defer hangtest.Scene(t, func() { TestAtlasFull(t) })()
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
		twice(t, c, want, func(x gfx.Canvas) {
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
	defer hangtest.Scene(t, func() { TestAtlasShared(t) })()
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
	defer hangtest.Scene(t, func() { TestAtlasFailed(t) })()
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 20, 20)
	defer c.Close()
	m := font(1, false)[0]
	img := gfx.NewSurface(9, 9)
	cover(img, gfx.RGB(1, 2, 3))
	begin(t, c)
	c.DrawImage(img, gfx.Rect{W: 9, H: 9}) // for the first time: not on a page
	end(t, c)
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
	defer hangtest.Scene(t, func() { TestColourAtlas(t) })()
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
		twice(t, c, want, func(x gfx.Canvas) {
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
	defer hangtest.Scene(t, func() { TestAtlasScarce(t) })()
	d := &scarce{Device: open(t).(*noRead).Device, most: 1} // the canvas
	p := New(&noRead{d, t}, 1<<30)
	c := newCanvas(t, p, 40, 20)
	m := font(1, false)[0]
	img := gfx.NewSurface(9, 9)
	want := gfx.NewSurface(40, 20)
	text := func(x gfx.Canvas) {
		for i := range 4 {
			x.DrawMask(m, i*9, 0, gfx.RGB(200, 0, 0))
		}
	}
	twice(t, c, want, text)
	same(t, c, want)
	d.most = 3
	twice(t, c, want, text)
	if len(d.live) != 1 {
		t.Error("a page was asked for right away")
	}
	p.clock += retryFrames
	for range 2 {
		twice(t, c, want, func(x gfx.Canvas) { text(x); x.DrawImage(img, gfx.Rect{Y: 10, W: 9, H: 9}) })
		same(t, c, want)
	}
	if len(d.live) != 3 {
		t.Errorf("%d textures, want the canvas and two pages", len(d.live))
	}
	c.Close()
	p.Close()
	if len(d.live) != 0 || p.size != 0 {
		t.Errorf("%d textures and %d bytes are left", len(d.live), p.size)
	}
}

// A page of the atlas never takes the place of a texture that a frame needs.
func TestAtlasStarve(t *testing.T) {
	defer hangtest.Scene(t, func() { TestAtlasStarve(t) })()
	m := font(1, false)[0]
	big := gfx.NewSurface(150, 150) // too large for a page
	cover(big, gfx.RGB(1, 2, 3))
	black := gfx.RGB(0, 0, 0)
	for name, then := range map[string]func(x gfx.Canvas){
		"picture":                     func(x gfx.Canvas) { x.DrawImage(big, gfx.Rect{X: 20, Y: 20, W: 150, H: 150}) },
		"mask painted with a picture": func(x gfx.Canvas) { x.DrawMask(m, 30, 30, gfx.Pattern{Image: big, RepeatX: true, RepeatY: true}) },
		"mask in a layer": func(x gfx.Canvas) {
			x.SaveLayer(0.5, gfx.SrcOver)
			x.DrawMask(m, 30, 30, black)
			x.Restore()
		},
		"mask in a blend mode": func(x gfx.Canvas) {
			x.SetBlendMode(gfx.Multiply)
			x.DrawMask(m, 30, 30, black)
			x.SetBlendMode(gfx.SrcOver)
		},
	} {
		// The canvas and one more, and the layer and backdrop of a mode.
		most := 2
		if name == "mask in a blend mode" {
			most = 3
		}
		d := &scarce{Device: open(t).(*noRead).Device, most: most}
		p := New(&noRead{d, t}, 1<<30)
		c := newCanvas(t, p, 200, 200)
		want := gfx.NewSurface(200, 200)
		for i := range 3 {
			twice(t, c, want, func(x gfx.Canvas) {
				x.Clear(gfx.RGB(200, 210, 220))
				x.DrawMask(m, 0, 0, black)
				x.DrawMask(m, 9, 0, black) // now there is a page
				then(x)
			})
			same(t, c, want)
			if t.Failed() {
				t.Fatal(name, i)
			}
		}
		c.Close()
		p.Close()
	}
}

// greyText is a Surface that gets LCD masks and draws them in grey.
type greyText struct{ *gfx.Surface }

func (greyText) LCDText() bool { return true }

func (x greyText) DrawMask(m *gfx.Mask, px, py int, paint gfx.Paint) {
	if m.LCD {
		m = &gfx.Mask{Pix: grey(nil, m, image.Rect(0, 0, m.W, m.H)), Stride: m.W, W: m.W, H: m.H, X: m.X, Y: m.Y}
	}
	x.Surface.DrawMask(m, px, py, paint)
}

// Text of a text.Renderer looks as on a Surface: in colour straight on what
// is opaque, else in grey.
func TestRenderer(t *testing.T) {
	defer hangtest.Scene(t, func() { TestRenderer(t) })()
	fonts, err := testfont.Fonts()
	if err != nil {
		t.Fatal(err)
	}
	face := text.NewFace(13, fonts.Regular...)
	r := text.NewRenderer()
	r.Subpixel = text.SubpixelRGB
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	const w, h = 300, 60
	white := gfx.RGB(255, 255, 255)
	for _, k := range []struct {
		name   string
		opaque bool
		set    func(x gfx.Canvas)
		want   func(s *gfx.Surface) gfx.Canvas
		colour bool
	}{
		{"straight", true, func(gfx.Canvas) {}, func(s *gfx.Surface) gfx.Canvas { return s }, true},
		// Nothing is behind the text here, so a Surface takes the mean.
		{"layer", true, func(x gfx.Canvas) { x.SaveLayer(0.7, gfx.SrcOver) }, func(s *gfx.Surface) gfx.Canvas { return s }, false},
		// Here it is opaque, and a Surface would have colour.
		{"layer with a panel", true, func(x gfx.Canvas) {
			x.SaveLayer(0.7, gfx.SrcOver)
			x.FillRect(gfx.Rect{W: w, H: h}, gfx.RGB(240, 240, 240))
		}, func(s *gfx.Surface) gfx.Canvas { return greyText{s} }, false},
		{"mode", true, func(x gfx.Canvas) { x.SetBlendMode(gfx.Multiply) }, func(s *gfx.Surface) gfx.Canvas { return greyText{s} }, false},
		{"translucent window", false, func(gfx.Canvas) {}, func(s *gfx.Surface) gfx.Canvas { return s }, true},
		{"nothing behind", false, func(x gfx.Canvas) { x.Clear(gfx.Color{}) }, func(s *gfx.Surface) gfx.Canvas { return s }, false},
	} {
		c := newCanvas(t, p, w, h)
		c.Opaque = k.opaque
		s := gfx.NewSurface(w, h)
		for range 3 { // past the atlas, into it and out of it
			begin(t, c)
			for _, x := range []gfx.Canvas{k.want(s), c} {
				x.Save()
				x.Clear(white)
				k.set(x)
				r.DrawString(x, face, "The quick brown fox jumps illii", 5, 20, gfx.RGB(0, 0, 0))
				r.DrawString(x, face, "over the lazy dog, 0123456789", 5.3, 45, gfx.RGB(0, 0, 0))
				x.Restore()
				x.Restore() // the layer, if there is one
			}
			end(t, c)
			got := read(t, c)
			if n, worst := difference(got, s, 2); n > 0 {
				t.Errorf("%s: %d pixels, %s", k.name, n, worst)
			}
			colour := false
			for i := 0; i < len(got.Pix); i += 4 {
				colour = colour || got.Pix[i] != got.Pix[i+2]
			}
			if colour != k.colour {
				t.Errorf("%s: text in colour is %v", k.name, colour)
			}
		}
		c.Close()
	}
}

// Glyphs on several pages, and a row of text with the backgrounds of its
// cells, are one draw. Only LCD text brings in its shader.
func TestRows(t *testing.T) {
	defer hangtest.Scene(t, func() { TestRows(t) })()
	d := open(t)
	p := New(d, 1<<26)
	p.side = 64 // several pages
	defer p.Close()
	const w, h = 400, 120
	c := newCanvas(t, p, w, h)
	defer c.Close()
	c.Opaque = true
	want := gfx.NewSurface(w, h)
	for _, lcd := range []bool{false, true} {
		glyphs := font(60, lcd)
		for i := range 3 {
			twice(t, c, want, func(x gfx.Canvas) {
				for j := range 240 {
					px, py := j%40*10, j/40*20
					bg := gfx.RGB(uint8(j), 200, uint8(j*7))
					x.FillRect(gfx.Rect{X: float64(px), Y: float64(py), W: 10, H: 20}, bg)
					x.DrawMask(glyphs[j%len(glyphs)], px+1, py+3, gfx.RGB(10, 20, 30))
				}
				if x != gfx.Canvas(c) || i == 0 {
					return
				}
				sh := device.Paint
				if lcd {
					sh = device.PaintLCD
				}
				if n := drawsOf(c); n != 1 || c.pass.Draws[0].Shader != sh {
					t.Errorf("LCD %v: %d draws, the first with shader %d", lcd, n, c.pass.Draws[0].Shader)
				}
			})
			same(t, c, want)
		}
		if len(p.coverage.pages) < 2 {
			t.Fatal("only one page")
		}
	}
}

// Solid colours look the same to the byte with LCD text's shader.
func TestSolidWithLCD(t *testing.T) {
	defer hangtest.Scene(t, func() { TestSolidWithLCD(t) })()
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	const w, h = 160, 120
	c := newCanvas(t, p, w, h)
	defer c.Close()
	c.Opaque = true
	// It covers nothing.
	none := &gfx.Mask{Pix: make([]uint8, 3), Stride: 3, W: 1, H: 1, LCD: true}
	glyphs := font(20, false)
	var got [2]*gfx.Surface
	for i, sh := range []device.Shader{device.Paint, device.PaintLCD} {
		begin(t, c)
		c.Clear(gfx.RGB(90, 100, 110))
		if sh == device.PaintLCD {
			c.DrawMask(none, 0, 0, gfx.RGB(0, 0, 0))
		}
		r := rand.New(rand.NewPCG(3, 3))
		for j := range 200 {
			col := gfx.Color{R: uint8(r.IntN(256)), G: uint8(r.IntN(256)), B: uint8(r.IntN(256)), A: uint8(r.IntN(256))}
			c.SetAlpha(r.Float64())
			switch j % 3 {
			case 0:
				c.Fill(new(gfx.Path).Circle(r.Float64()*w, r.Float64()*h, r.Float64()*30), col)
			case 1:
				c.FillRect(gfx.Rect{X: float64(r.IntN(w)), Y: float64(r.IntN(h)), W: 20, H: 20}, col)
			case 2:
				c.DrawMask(glyphs[r.IntN(len(glyphs))], r.IntN(w), r.IntN(h), col)
			}
		}
		for _, q := range c.pass.Draws {
			if q.Shader != sh {
				t.Errorf("shader %d, want only %d", q.Shader, sh)
			}
		}
		end(t, c)
		got[i] = read(t, c)
	}
	if n, worst := difference(got[0], got[1], 0); n > 0 {
		t.Errorf("%d pixels, %s", n, worst)
	}
}

// A frame can have more draws than the software driver takes at once.
func TestManyDraws(t *testing.T) {
	defer hangtest.Scene(t, func() { TestManyDraws(t) })()
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 200, 100)
	defer c.Close()
	// Each needs a draw of its own after the other.
	a, b := gfx.NewSurface(129, 1), gfx.NewSurface(129, 1)
	cover(a, gfx.RGB(200, 0, 0))
	cover(b, gfx.RGB(0, 0, 200))
	begin(t, c)
	const n = 35000
	for i := range n {
		y := float64(i % 100)
		c.DrawImage(a, gfx.Rect{Y: y, W: 129, H: 1})
		c.DrawImage(b, gfx.Rect{X: 71, Y: y, W: 129, H: 1})
	}
	end(t, c)
	got := read(t, c)
	at(t, got, 10, 99, gfx.RGB(200, 0, 0))
	at(t, got, 199, 99, gfx.RGB(0, 0, 200))
}

// Masks that are drawn in every frame don't keep every page for ever.
func TestAtlasStuck(t *testing.T) {
	defer hangtest.Scene(t, func() { TestAtlasStuck(t) })()
	d := open(t)
	p := New(d, 1<<26)
	p.side = 256
	defer p.Close()
	c := newCanvas(t, p, 400, 400)
	defer c.Close()
	r := rand.New(rand.NewPCG(1, 1))
	mask := func() *gfx.Mask {
		m := &gfx.Mask{Pix: make([]uint8, 144), Stride: 12, W: 12, H: 12}
		for i := range m.Pix {
			m.Pix[i] = uint8(r.IntN(256))
		}
		return m
	}
	draw := func(masks []*gfx.Mask) {
		for i, m := range masks {
			c.DrawMask(m, i%25*16, i/25*16%400, gfx.RGB(0, 0, 0))
		}
	}
	var old []*gfx.Mask
	begin(t, c)
	for len(p.coverage.pages) < 4 || p.coverage.pages[3].height < 240 {
		m := mask()
		old = append(old, m)
		draw([]*gfx.Mask{m, m})
	}
	end(t, c)
	// One mask of each page stays in use.
	var live []*gfx.Mask
	begin(t, c)
	seen := map[*page]bool{}
	for _, m := range old {
		if g, _ := p.mask(c, m); g != nil && !seen[g] {
			seen[g] = true
			live = append(live, m)
		}
	}
	end(t, c)
	fresh := make([]*gfx.Mask, 100)
	for i := range fresh {
		fresh[i] = mask()
	}
	const frames = 100
	sent, emptied, last := 0, 0, p.coverage.unstuck
	for range frames {
		begin(t, c)
		draw(live)
		draw(fresh)
		sent = c.f.Paints.Len()
		end(t, c)
		if p.coverage.unstuck != last {
			emptied, last = emptied+1, p.coverage.unstuck
		}
	}
	if len(live) != 4 || sent != 0 {
		t.Errorf("%d live masks; %d bytes of new ones are still sent in every frame", len(live), sent)
	}
	if emptied == 0 || emptied > frames/unstickFrames+1 {
		t.Errorf("a page was emptied %d times in %d frames", emptied, frames)
	}
}

// Many masks that are new in one frame are remembered to the next.
func TestAtlasSeen(t *testing.T) {
	defer hangtest.Scene(t, func() { TestAtlasSeen(t) })()
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 1000, 1000)
	defer c.Close()
	masks := make([]*gfx.Mask, 9000)
	for i := range masks {
		m := &gfx.Mask{Pix: make([]uint8, 64), Stride: 8, W: 8, H: 8}
		m.Pix[0], m.Pix[1] = uint8(i), uint8(i>>8)
		masks[i] = m
	}
	sent := 0
	for range 3 {
		begin(t, c)
		for i, m := range masks {
			c.DrawMask(m, i%100*9, i/100*9, gfx.RGB(0, 0, 0))
		}
		sent = c.f.Paints.Len()
		end(t, c)
	}
	if sent != 0 {
		t.Errorf("%d bytes are still sent past the atlas", sent)
	}
}

// A small picture goes on a page when it is seen again. One that changes in
// every frame leaves nothing behind.
func TestPictureSeenAgain(t *testing.T) {
	defer hangtest.Scene(t, func() { TestPictureSeenAgain(t) })()
	d := &scarce{Device: open(t).(*noRead).Device, most: 100}
	p := New(&noRead{d, t}, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, 20, 10)
	defer c.Close()
	s := gfx.NewSurface(10, 10)
	show := func(col gfx.Color) {
		cover(s, col)
		begin(t, c)
		c.DrawImage(s, gfx.Rect{W: 10, H: 10})
		c.DrawImage(s, gfx.Rect{X: 10, W: 10, H: 10})
		end(t, c)
		got := read(t, c)
		at(t, got, 5, 5, col)
		at(t, got, 15, 5, col)
	}
	for i := range 20 {
		show(gfx.RGB(uint8(i), 1, 2))
		if len(p.pictures) != 0 || len(d.live) != 1 || p.size != 0 {
			t.Fatalf("frame %d: %d pictures and %d textures are kept", i, len(p.pictures), len(d.live))
		}
	}
	for range 2 {
		show(gfx.RGB(19, 1, 2))
		if len(p.pictures) != 1 || len(p.colours.pages) != 1 || len(d.live) != 2 {
			t.Fatalf("%d pictures on %d pages, %d textures", len(p.pictures), len(p.colours.pages), len(d.live))
		}
	}
}
