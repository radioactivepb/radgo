package colorglyph

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"git.radon.win/radon/radgo/internal/colrtest"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Rasterize gives the pixels Draw does with the pen at the same place.
func TestRasterizeMatchesDraw(t *testing.T) {
	fg := gfx.RGB(10, 200, 30)
	n := 0
	for _, name := range []string{"colr.ttf", "bitmap.ttf"} {
		f := open(t, name)
		for g := range f.Sfnt().NumGlyphs() {
			id := sfnt.GlyphID(g)
			if !f.IsColorGlyph(id) {
				if _, err := f.Rasterize(id, 40, 0, fg, 512, nil); !errors.Is(err, ErrNotColor) {
					t.Errorf("%s glyph %d: %v, want ErrNotColor", name, g, err)
				}
				continue
			}
			im, err := f.Rasterize(id, 40, 0.25, fg, 512, nil)
			if err != nil {
				t.Errorf("%s glyph %d: %v", name, g, err)
				continue
			}
			a, b := gfx.NewSurface(160, 160), gfx.NewSurface(160, 160)
			f.Draw(a, id, 40, 60.25, 100, fg, nil)
			if im.Surface != nil {
				n++
				b.DrawImage(im.Surface, gfx.Rect{X: float64(60 + im.X), Y: float64(100 + im.Y), W: float64(im.Surface.W), H: float64(im.Surface.H)})
			}
			// The offset of the glyph's own surface may round the last bit
			// of an edge differently.
			for i := range a.Pix {
				if d := int(a.Pix[i]) - int(b.Pix[i]); d > 2 || d < -2 {
					t.Errorf("%s glyph %d: Rasterize and Draw differ at %d by %d", name, g, i, d)
					break
				}
			}
		}
	}
	if n < 20 {
		t.Errorf("only %d glyphs drew something", n)
	}
}

func TestRasterizeErrors(t *testing.T) {
	fg := gfx.RGB(0, 0, 0)
	f := hostileFont(t, colrtest.V1(map[uint16][]byte{1: colrtest.GlyphSolid(1)}, nil))
	if _, err := f.Rasterize(1, 100, 0, fg, 32, nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a 100 px glyph in 32 px: %v", err)
	}
	for _, size := range []float64{math.NaN(), math.Inf(1), -20} {
		if im, err := f.Rasterize(1, size, 0, fg, 512, nil); err == nil {
			t.Errorf("size %g: %+v", size, im)
		}
	}
	if _, err := hostileFont(t, colrtest.Nest(60)).Rasterize(1, 16, 0, fg, 512, nil); !errors.Is(err, ErrTooComplex) {
		t.Errorf("60 nested composites: %v", err)
	}
	// A glyph refused does not cost making its surface.
	nest := hostileFont(t, colrtest.Nest(60))
	if n := heapGrowth(func() { nest.Rasterize(1, 3000, 0, fg, 4096, nil) }); n > 1<<20 {
		t.Errorf("refusing a large glyph allocates %d bytes", n)
	}
	// Large in area though not a side past maxSide, and opts' budget.
	wide := hostileFont(t, colrtest.V1(map[uint16][]byte{1: colrtest.GlyphSolid(1)}, nil))
	if im, err := wide.Rasterize(1, 7000, 0, fg, 1<<14, nil); !errors.Is(err, ErrTooComplex) {
		t.Errorf("a glyph of over %d pixels: %+v, %v", colorMaxGroupPixels, im, err)
	}
	if _, err := f.Rasterize(1, 100, 0, fg, 512, &Options{MaxWork: 10}); !errors.Is(err, ErrTooComplex) {
		t.Errorf("a glyph over MaxWork: %v", err)
	}
}

// Options counts the work of glyphs and refuses the ones past MaxWork,
// without changing what the others look like.
func TestOptions(t *testing.T) {
	fg := gfx.RGB(0, 0, 0)
	f := hostileFont(t, colrtest.GridFont(1, 100, colrtest.GlyphSolid(1)))
	plain := gfx.NewSurface(64, 64)
	f.Draw(plain, 1, 32, 10, 50, fg, nil)
	var one int64
	s := gfx.NewSurface(64, 64)
	if !f.Draw(s, 1, 32, 10, 50, fg, &Options{Work: &one}) || !bytes.Equal(s.Pix, plain.Pix) || blank(s) {
		t.Fatal("drawn differently with Options")
	}
	if one < 100*32*8 {
		t.Fatalf("work %d", one)
	}
	var work int64
	drawn := 0
	for range 100 {
		if f.Draw(s, 1, 32, 10, 50, fg, &Options{MaxWork: 10 * one, Work: &work}) {
			drawn++
		}
	}
	if drawn < 8 || drawn > 10 || work > 11*one {
		t.Errorf("drew %d with work %d, one takes %d", drawn, work, one)
	}
	// Without Work, MaxWork is for the one glyph.
	s = gfx.NewSurface(64, 64)
	if f.Draw(s, 1, 32, 10, 50, fg, &Options{MaxWork: one / 4}) || !blank(s) {
		t.Error("drew a glyph over MaxWork")
	}
	// A bitmap counts its decoding, once.
	b := open(t, "bitmap.ttf")
	id := b.Sfnt().GlyphIndex('A')
	var first, second int64
	b.Draw(s, id, 32, 10, 50, fg, &Options{Work: &first})
	b.Draw(s, id, 32, 10, 50, fg, &Options{Work: &second})
	if first <= second || second == 0 {
		t.Errorf("a bitmap's work is %d, then %d", first, second)
	}
	// So do paints that draw nothing.
	root, layers := colrtest.Grid(64, 255, colrtest.Layers(0, 0))
	var walk int64
	hostileFont(t, colrtest.V1(map[uint16][]byte{1: root}, layers)).Draw(s, 1, 32, 10, 50, fg, &Options{Work: &walk})
	if walk < 16000*colorWalkWork {
		t.Errorf("walking 16384 paints counts %d", walk)
	}
}

// A CBLC table with many records is searched once a glyph to know
// whether it is in colour, and its size counts as work.
func TestStrikeRecords(t *testing.T) {
	be := binary.BigEndian
	const records = 1 << 16
	b := make([]byte, 8+48+8*records)
	be.PutUint32(b, 0x00030000)
	be.PutUint32(b[4:], 1)
	be.PutUint32(b[8:], 56)
	be.PutUint32(b[16:], records)
	b[52], b[53], b[54] = 20, 20, 32
	be.PutUint16(b[50:], 0xFFFF)
	raw := colrtest.Font(t, colrtest.V1(map[uint16][]byte{1: colrtest.GlyphSolid(1)}, nil))
	withCBLC := func(b []byte) *Font {
		// In the place of the name table, which nothing here reads.
		return parseHostile(t, bytes.Replace(colrtest.SwapTable(t, raw, "name", b), []byte("name"), []byte("CBLC"), 1))
	}
	f := withCBLC(b)
	if f.strikeRecords != records {
		t.Fatalf("%d records, want %d", f.strikeRecords, records)
	}
	if len(f.isColor) != 1 {
		t.Errorf("%d answers kept", len(f.isColor))
	}
	var work int64
	f.Draw(gfx.NewSurface(32, 32), 1, 16, 0, 20, gfx.RGB(0, 0, 0), &Options{Work: &work})
	if work < records*colorScanWork {
		t.Errorf("work %d for %d records", work, records)
	}
	// A count past the end of the table is not believed.
	be.PutUint32(b[16:], 1<<31)
	f = withCBLC(b)
	if f.strikeRecords > int64(len(b)) {
		t.Errorf("%d records in %d bytes", f.strikeRecords, len(b))
	}
}
