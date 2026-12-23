package text

import (
	"image"
	"testing"

	"git.radon.win/radon/radgo/internal/colrtest"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Colour glyphs over the painter's budget (radui-go #77). The budget
// itself is tested in radlib's image/gfx/colorglyph; here is what the
// Renderer does with such a glyph.

// countCanvas is a Surface that counts what is drawn on it, and says it
// is w by h pixels.
type countCanvas struct {
	*gfx.Surface
	w, h                  int
	layers, fills, images int
}

func (c *countCanvas) Size() (w, h int)      { return c.w, c.h }
func (c *countCanvas) Clip() image.Rectangle { return image.Rect(0, 0, c.w, c.h) }

func (c *countCanvas) SaveLayer(alpha float64, mode gfx.BlendMode) {
	c.layers++
	c.Surface.SaveLayer(alpha, mode)
}
func (c *countCanvas) FillRect(r gfx.Rect, p gfx.Paint) { c.fills++; c.Surface.FillRect(r, p) }
func (c *countCanvas) Fill(p *gfx.Path, pt gfx.Paint)   { c.fills++; c.Surface.Fill(p, pt) }
func (c *countCanvas) DrawImage(src *gfx.Surface, dst gfx.Rect) {
	c.images++
	c.Surface.DrawImage(src, dst)
}

// blank reports whether s is still all zero.
func blank(s *gfx.Surface) bool {
	for _, v := range s.Pix {
		if v != 0 {
			return false
		}
	}
	return true
}

// TestColorOverBudget checks that both of the Renderer's paths, cached
// and painted in place, fill the outline of a glyph over the budget.
func TestColorOverBudget(t *testing.T) {
	fg := gfx.RGB(0, 0, 0)
	root, layers := colrtest.Grid(64, 255, colrtest.GlyphSolid(1))
	f, err := Parse(colrtest.Zigzag(t, colrtest.V1Clip(map[uint16][]byte{1: root}, layers, colrtest.EmClip), 1, 26000, false))
	if err != nil {
		t.Fatal(err)
	}
	if !f.IsColorGlyph(1) {
		t.Fatal("glyph 1 is not a colour glyph")
	}
	for _, rotate := range []bool{false, true} {
		s := &countCanvas{Surface: gfx.NewSurface(64, 64), w: 64, h: 64}
		if rotate {
			s.Rotate(0.1)
		}
		NewRenderer().DrawRun(s, Run{Size: 16, Glyphs: []Glyph{{Font: f, ID: 1}}}, 10, 40, fg)
		if s.images != 0 || s.layers != 0 || s.fills > 1 || blank(s.Surface) {
			t.Errorf("rotated %v: %d images, %d layers, %d fills; want the outline only", rotate, s.images, s.layers, s.fills)
		}
	}
}

// TestColorTooLarge draws the glyphs of colr.ttf at 5000 pixels or more
// a side, over the budget's 16 Mi pixels, on a canvas that only claims
// to be that big: the Renderer fills the outline.
func TestColorTooLarge(t *testing.T) {
	f, err := Parse(colrtest.Base(t))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for g := range f.Sfnt().NumGlyphs() {
		id := sfnt.GlyphID(g)
		b, ok := f.ColorGlyphBounds(id, 1)
		if !ok {
			continue
		}
		n++
		size := 5000 / min(b.W, b.H)
		s := &countCanvas{Surface: gfx.NewSurface(64, 64), w: int(b.W*size) + 10, h: int(b.H*size) + 10}
		NewRenderer().DrawRun(s, Run{Size: size, Glyphs: []Glyph{{Font: f, ID: id}}}, 5-b.X*size, 5-b.Y*size, gfx.RGB(0, 0, 0))
		if s.images != 0 || s.layers != 0 {
			t.Errorf("glyph %d at %.0f px: the Renderer drew %d images and %d layers", g, size, s.images, s.layers)
		}
	}
	if n == 0 {
		t.Error("no colour glyph has bounds")
	}
}

// FuzzColorPaint draws glyphs of colr.ttf with a fuzzed COLR table
// through the Renderer, cached and painted in place. It must not panic,
// and the canvas state must come back as it was.
func FuzzColorPaint(f *testing.F) {
	b := colrtest.Base(f)
	f.Add(colrtest.Table(f, b, "COLR"))
	f.Add(colrtest.Nest(3))
	f.Add(colrtest.Nest(20))
	f.Add(colrtest.Thin(1, 3, colrtest.CompositeMode(colrtest.Solid(), colrtest.Glyph(2, colrtest.Sweep(5)), 24)))
	f.Fuzz(func(t *testing.T, colr []byte) {
		if len(colr) > 1<<16 {
			return
		}
		fo, err := Parse(colrtest.SwapTable(t, b, "COLR", colr))
		if err != nil {
			return
		}
		r := NewRenderer()
		for g := range min(fo.Sfnt().NumGlyphs(), 8) {
			id := sfnt.GlyphID(g)
			s := gfx.NewSurface(48, 48)
			s.Translate(3, 2)
			for range 2 {
				m, clip := s.Transform(), s.Clip()
				r.DrawRun(s, Run{Size: 13, Glyphs: []Glyph{{Font: fo, ID: id}}}, 4, 30, gfx.RGB(10, 20, 30))
				if s.Transform() != m || s.Clip() != clip {
					t.Fatalf("glyph %d: canvas state changed", g)
				}
				s.Rotate(0.2) // painted in place the second time
			}
		}
	})
}
