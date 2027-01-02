package paint

import (
	"image"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// A row knows of the pixels that a plain list of them would, or of fewer if
// it has too many parts.
func TestOpaqueRow(t *testing.T) {
	const w = 40
	r := rand.New(rand.NewPCG(4, 5))
	missed := 0
	for range 2000 {
		var o opaqueArea
		want := [w]bool{}
		for range 12 {
			x0 := r.IntN(w)
			x1 := x0 + 1 + r.IntN(w-x0)
			switch r.IntN(3) {
			case 0:
				o.remove(image.Rect(x0, 0, x1, 1))
				clear(want[x0:x1])
			case 1:
				o.add(image.Rect(x0, 0, x1, 1), image.Pt(w, 1))
				for x := x0; x < x1; x++ {
					want[x] = true
				}
			case 2:
				to := r.IntN(w - (x1 - x0) + 1)
				o.copy(image.Pt(to, 0), &o, image.Rect(x0, 0, x1, 1), image.Pt(w, 1))
				copy(want[to:], append([]bool(nil), want[x0:x1]...))
			}
			for x := range w {
				got := len(o.rows) > 0 && o.rows[0].has(int32(x), int32(x)+1)
				if got && !want[x] {
					t.Fatalf("%d is known as opaque: %v, want %v", x, o.rows[0], want)
				}
				if want[x] && !got {
					missed++
				}
			}
			if len(o.rows) == 0 {
				continue
			}
			q := o.rows[0]
			for i, s := range q.spans[:q.n] {
				if s.x0 >= s.x1 || i > 0 && s.x0 <= q.spans[i-1].x1 {
					t.Fatalf("spans %v", q)
				}
			}
		}
	}
	if missed > 2000 {
		t.Errorf("%d pixels were missed", missed)
	}
}

// Whatever is drawn, a canvas takes no pixel for opaque that isn't.
func TestOpaqueArea(t *testing.T) {
	defer hangtest.Scene(t, func() { TestOpaqueArea(t) })()
	const w, h = 200, 150
	p := New(open(t), 1<<26)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	seeds := uint64(150)
	if testing.Short() {
		seeds = 40
	}
	known, opaque := 0, 0
	for seed := range seeds {
		if err := c.Resize(w, h); err != nil {
			t.Fatal(err)
		}
		g := newGen(seed, w, h)
		g.effects = seed%4 == 0
		g.plain = seed%2 == 0
		for range 3 {
			begin(t, c)
			if g.flag() {
				// The panel of a menu, without which little is opaque.
				c.Clear(gfx.Color{})
				c.Fill(new(gfx.Path).RoundRect(gfx.Rect{X: 9.5, Y: 8, W: 170, H: 130}, 12), gfx.RGB(240, 240, 240))
			}
			for range 3 {
				list := g.scene(3 + g.IntN(8))
				for _, q := range list {
					q.do(c)
				}
				for range list {
					c.Restore()
				}
				c.st = state{xf: gfx.Identity, clip: c.base.box}
				switch g.IntN(5) {
				case 0, 1:
					r := image.Rect(g.IntN(w), g.IntN(h), g.IntN(w), g.IntN(h))
					c.CopyArea(r, image.Pt(g.IntN(w)-20, g.IntN(h)-20))
				case 2:
					c.SaveBackdrop()
				case 3:
					c.DrawBackdrop(image.Rect(g.IntN(w), g.IntN(h), g.IntN(w), g.IntN(h)))
				}
			}
			end(t, c)
			got := read(t, c)
			for y := range h {
				for x := range w {
					is := got.Pix[y*got.Stride+4*x+3] == 255
					if is {
						opaque++
					}
					if len(c.opaque.rows) > 0 && c.opaque.rows[y].has(int32(x), int32(x)+1) {
						if known++; !is {
							t.Fatalf("seed %d: (%d,%d) isn't opaque: %v", seed, x, y, got.Pixel(x, y))
						}
					}
				}
			}
		}
	}
	t.Logf("%d of %d opaque pixels were known", known, opaque)
	if known < opaque/2 {
		t.Error("too few")
	}
}

// Text on a canvas that can be seen through looks as on a Surface: in
// colour on what is opaque, in grey elsewhere, and both in one glyph.
func TestTextOnPanels(t *testing.T) {
	defer hangtest.Scene(t, func() { TestTextOnPanels(t) })()
	const w, h = 200, 150
	d := open(t)
	p := New(d, 1<<26)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	for seed := range uint64(30) {
		if err := c.Resize(w, h); err != nil {
			t.Fatal(err)
		}
		want := gfx.NewSurface(w, h)
		glyphs := glyphsOf(int(seed))
		r := rand.New(rand.NewPCG(seed, 8))
		moved := 0
		paint := func(x gfx.Canvas) {
			x.Clear(gfx.Color{})
			q := rand.New(rand.NewPCG(seed, 9))
			x.Fill(new(gfx.Path).RoundRect(gfx.Rect{X: 12, Y: 10.5, W: 150, H: 120}, 14), gfx.RGB(250, 248, 240))
			x.FillRect(gfx.Rect{X: 20, Y: float64(30 + moved), W: 120, H: 20}, gfx.RGBA(40, 90, 200, 120))
			x.Fill(new(gfx.Path).Circle(150, 90, 38), gfx.RGB(40, 90, 200))
			x.SetBlendMode(gfx.DstOut) // a hole
			x.FillRect(gfx.Rect{X: 60, Y: 70, W: 31, H: 22}, gfx.RGBA(0, 0, 0, 200))
			x.SetBlendMode(gfx.SrcOver)
			// Each glyph has its own place: what many of them cover
			// together can be opaque without the canvas knowing.
			for y := 4; y < h; y += 27 {
				for z := 4; z < w; z += 17 {
					k := gfx.RGB(uint8(q.IntN(256)), 20, uint8(q.IntN(256)))
					if q.IntN(4) == 0 {
						k.A = 130
					}
					x.DrawMask(glyphs[q.IntN(len(glyphs))], z+q.IntN(4), y+q.IntN(4), k)
				}
			}
		}
		twice(t, c, want, paint)
		same(t, c, want)
		for range 4 { // parts of it again
			moved = r.IntN(40)
			part := gfx.Rect{X: float64(r.IntN(w)), Y: float64(r.IntN(h)), W: float64(r.IntN(w)), H: float64(r.IntN(h))}
			round := r.IntN(3) == 0
			twice(t, c, want, func(x gfx.Canvas) {
				x.ClipRect(part)
				if round {
					x.ClipPath(new(gfx.Path).RoundRect(gfx.Rect{X: 5, Y: 5, W: 170, H: 130}, 20))
				}
				paint(x)
			})
			same(t, c, want)
			if t.Failed() {
				t.Fatal("seed", seed)
			}
		}
		n := 0
		for i := 0; i < len(want.Pix); i += 4 {
			if want.Pix[i+3] == 255 {
				n++
			}
		}
		if n < 5000 {
			t.Fatalf("only %d pixels are opaque", n)
		}
	}
}
