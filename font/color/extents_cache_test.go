package color

import (
	"encoding/binary"
	stdcolor "image/color"
	"sync"
	"testing"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
)

// zigzagGlyf returns glyf and long-format loca tables for numGlyphs
// glyphs: glyph 0 is empty and every glyph in big is a single contour of
// n on-curve points in a zigzag, as in the font that found #182.
func zigzagGlyf(numGlyphs int, big map[int]bool, n int) (glyf, loca []byte) {
	loca = make([]byte, 4*(numGlyphs+1))
	for g := 0; g < numGlyphs; g++ {
		binary.BigEndian.PutUint32(loca[4*g:], uint32(len(glyf)))
		if big[g] {
			h := make([]byte, 10+2+2)
			binary.BigEndian.PutUint16(h[0:], 1)            // numberOfContours
			binary.BigEndian.PutUint16(h[4:], 0xFFF6)       // yMin -10
			binary.BigEndian.PutUint16(h[6:], uint16(n*3))  // xMax
			binary.BigEndian.PutUint16(h[8:], 300)          // yMax
			binary.BigEndian.PutUint16(h[10:], uint16(n-1)) // endPtsOfContours[0]
			// instructionLength 0 (h[12:14])
			flags := make([]byte, n)
			xs := make([]byte, n)
			ys := make([]byte, n)
			for i := range flags {
				// on curve, short x and y; x always +3 or -1, y +200
				// or -150 (plus g, so glyphs differ).
				f := byte(0x01 | 0x02 | 0x04)
				if i%2 == 0 {
					f |= 0x10 | 0x20
					xs[i], ys[i] = 3, byte(200-g%50)
				} else {
					xs[i], ys[i] = 1, 150
				}
				flags[i] = f
			}
			glyf = append(glyf, h...)
			glyf = append(glyf, flags...)
			glyf = append(glyf, xs...)
			glyf = append(glyf, ys...)
			for len(glyf)%4 != 0 {
				glyf = append(glyf, 0)
			}
		}
	}
	binary.BigEndian.PutUint32(loca[4*numGlyphs:], uint32(len(glyf)))
	return glyf, loca
}

// hostileExtentsFont builds the #182 font: glyph 1 paints, through two
// levels of 255 layers, PaintGlyph of the zigzag glyphs 2 and up, up to
// the edge limit; none has a clip box.
func hostileExtentsFont(t testing.TB, points, zigzags int) *Font {
	numGlyphs := 2 + zigzags
	big := map[int]bool{}
	for g := 2; g < numGlyphs; g++ {
		big[g] = true
	}
	glyf, loca := zigzagGlyf(numGlyphs, big, points)
	head := make([]byte, 54)
	binary.BigEndian.PutUint32(head[0:], 0x00010000)
	binary.BigEndian.PutUint32(head[12:], 0x5F0F3CF5)
	binary.BigEndian.PutUint16(head[18:], 1000)
	binary.BigEndian.PutUint16(head[50:], 1) // long loca
	var layers [][]byte
	for i := 0; i < 255; i++ {
		layers = append(layers, colrLayers(255, 255))
	}
	for i := 0; i < 255; i++ {
		layers = append(layers, glyphSolid(uint16(2+i%zigzags)))
	}
	colr := colrV1(map[uint16][]byte{1: colrLayers(255, 0)}, layers)
	return buildFont(t, numGlyphs, map[string][]byte{"COLR": colr, "glyf": glyf, "loca": loca, "head": head})
}

// TestExtentsHostileCached is the regression test for #182: a colour
// glyph without a clip box that clips to a 65,535-point glyph thousands
// of times. Extents used to read the outline once per clip, 16 Mi
// segments (the whole budget) on every call; now each outline is read
// once per font and repeated calls cost no outline reads at all. The
// bound is on segments read, not on time.
func TestExtentsHostileCached(t *testing.T) {
	const points = 65535
	f := hostileExtentsFont(t, points, 1)
	want := referenceExtents(f, 1)
	for i := 0; i < 3; i++ {
		got, ok := f.Extents(1, nil)
		if !ok || got != want {
			t.Fatalf("call %d: got %v %v, want %v", i, got, ok, want)
		}
	}
	// One full read to fill the cache, and the partial read where the
	// budget runs out.
	if n := f.segsWalked.Load(); n > 2*points {
		t.Errorf("read %d outline segments in 3 calls, want at most %d", n, 2*points)
	}
}

// TestExtentsCacheIdentical compares Extents, which caches outline
// bounds, with the uncached walk it replaced, on fonts where the budget
// runs out and where it does not, with one and with many outlines.
func TestExtentsCacheIdentical(t *testing.T) {
	for _, tc := range []struct{ points, zigzags int }{
		// The budget runs out inside about the 4,097th of 16,384 clips.
		{4096, 7},
		// It does not.
		{200, 3}, {10, 255}, {1, 2},
	} {
		if testing.Short() && tc.points > 1000 {
			continue // TestExtentsHostileCached runs out of budget too
		}
		f := hostileExtentsFont(t, tc.points, tc.zigzags)
		for g := 0; g < 2+tc.zigzags && g < 6; g++ {
			want, wok := uncachedExtents(f, sfnt.GlyphID(g))
			got, ok := f.Extents(sfnt.GlyphID(g), nil)
			if got != want || ok != wok {
				t.Errorf("%d points x %d glyph %d: got %v %v, want %v %v", tc.points, tc.zigzags, g, got, ok, want, wok)
			}
		}
	}
	f := loadTestFont(t)
	for g := 0; g < f.sf.NumGlyphs(); g++ {
		want, wok := uncachedExtents(f, sfnt.GlyphID(g))
		got, ok := f.Extents(sfnt.GlyphID(g), nil)
		if got != want || ok != wok {
			t.Errorf("colr.ttf glyph %d: got %v %v, want %v %v", g, got, ok, want, wok)
		}
	}
}

// TestExtentsPainterBudget (S1) compares extentsPainter with the uncached
// painter clip by clip, with the budget set around the outline size, so a
// partial read or a missing budget charge changes a clip or the budget.
func TestExtentsPainterBudget(t *testing.T) {
	f := hostileExtentsFont(t, 300, 3)
	var o sfnt.Outline
	if err := f.sf.LoadGlyph(2, &o); err != nil {
		t.Fatal(err)
	}
	n := int64(len(o.Segments))
	budgets := []int64{0, 1, 2, 150, n - 1, n, n + 1, n + 2, 2*n - 1, 2 * n, 2*n + 1, 400, 1000}
	for _, budget := range budgets {
		for _, seq := range [][]sfnt.GlyphID{{2}, {2, 3}, {3, 2, 4}, {4, 4, 4, 4}} {
			var a extentsPainter
			a.init(f)
			a.budget = budget
			var b uncachedPainter
			b.init(nil)
			b.sf = f.sf
			b.budget = budget
			for i, g := range seq {
				a.PushClipGlyph(g)
				b.PushClipGlyph(g)
				if a.budget != b.budget {
					t.Fatalf("budget %d seq %v step %d: budget %d, want %d", budget, seq, i, a.budget, b.budget)
				}
				if ac, bc := a.clips[len(a.clips)-1], b.clips[len(b.clips)-1]; ac != bc {
					t.Fatalf("budget %d seq %v step %d: clip %v, want %v", budget, seq, i, ac, bc)
				}
			}
		}
	}
}

// TestExtentsResultCached (N1): a second Extents call is answered from
// the result cache and reads no outline segments, even when the first
// call ran out of budget (which re-reads a partial prefix).
func TestExtentsResultCached(t *testing.T) {
	f := hostileExtentsFont(t, 65535, 1) // the budget runs out
	first, ok1 := f.Extents(1, nil)
	n := f.segsWalked.Load()
	if n == 0 {
		t.Fatal("first call read no segments")
	}
	second, ok2 := f.Extents(1, nil)
	if first != second || ok1 != ok2 {
		t.Errorf("second call %v %v, first %v %v", second, ok2, first, ok1)
	}
	if m := f.segsWalked.Load(); m != n {
		t.Errorf("second call read %d segments, want 0", m-n)
	}
}

// TestExtentsConcurrent calls Extents from several goroutines (for -race).
func TestExtentsConcurrent(t *testing.T) {
	f := hostileExtentsFont(t, 50, 3)
	want := referenceExtents(f, 1)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for g := 0; g < 5; g++ {
				got, _ := f.Extents(sfnt.GlyphID(g), nil)
				if g == 1 && got != want {
					t.Errorf("got %v, want %v", got, want)
				}
			}
		}()
	}
	wg.Wait()
}

func referenceExtents(f *Font, g sfnt.GlyphID) Extents {
	e, _ := uncachedExtents(f, g)
	return e
}

// uncachedExtents is Extents as it was before #182: no result cache, and
// every clip reads the outline again, segment by segment, charging the
// budget as it goes.
func uncachedExtents(f *Font, g sfnt.GlyphID) (Extents, bool) {
	if e, ok := f.bitmapExtents(uint32(g), 0); ok {
		return e, true
	}
	if !f.colr.hasData() {
		return Extents{}, false
	}
	if e, ok := f.colr.clipBox(uint32(g)); ok {
		return e, true
	}
	var x uncachedPainter
	x.init(nil)
	x.sf = f.sf
	if !f.paintGlyphCtx(uint32(g), &x, &PaintOptions{}, true, &x.budget) {
		return Extents{}, false
	}
	return x.groups[len(x.groups)-1].ext.glyphExtents(), true
}

type uncachedPainter struct {
	extentsPainter
	sf *sfnt.Font
}

func (x *uncachedPainter) PushClipGlyph(g sfnt.GlyphID) {
	e := voidExtents
	if x.budget >= 0 && x.sf.LoadGlyph(g, &x.outline) == nil {
		for _, s := range x.outline.Segments {
			x.budget--
			if x.budget < 0 {
				break
			}
			addSegment(&e, s)
		}
	}
	x.pushClip(e)
}

func (x *uncachedPainter) FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, fg bool) {
	x.PushClipGlyph(g)
	x.paint()
	x.PopClip()
}

// BenchmarkExtentsHostile measures repeated Extents calls on the #182
// glyph (about 0.5 s each before the fix).
func BenchmarkExtentsHostile(b *testing.B) {
	f := hostileExtentsFont(b, 65535, 1)
	for i := 0; i < b.N; i++ {
		f.Extents(1, nil)
	}
}
