package colorglyph

import (
	"bytes"
	"image"
	"math"
	"os"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/internal/colrtest"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Hostile COLR v1 fonts (radui-go #77): a small COLR table that asks for
// minutes of pixel work or gigabytes of layers per glyph. The fonts come
// from internal/colrtest.

func hostileFont(tb testing.TB, colr []byte) *Font {
	tb.Helper()
	return parseHostile(tb, colrtest.Font(tb, colr))
}

func parseHostile(tb testing.TB, b []byte) *Font {
	tb.Helper()
	f := parse(tb, b)
	if !f.IsColorGlyph(1) {
		tb.Fatal("glyph 1 is not a colour glyph")
	}
	return f
}

func parse(tb testing.TB, b []byte) *Font {
	tb.Helper()
	sf, err := sfnt.Parse(b)
	if err != nil {
		tb.Fatal(err)
	}
	return New(sf)
}

// open reads a font of radlib's font/color/testdata.
func open(tb testing.TB, name string) *Font {
	tb.Helper()
	b, err := os.ReadFile("../../../font/color/testdata/" + name)
	if err != nil {
		tb.Fatal(err)
	}
	return parse(tb, b)
}

// countCanvas is a Surface that counts what is drawn on it: the colour
// painter draws a glyph on it as one image, and nothing else.
type countCanvas struct {
	*gfx.Surface
	layers, fills int
	stack         []bool // per Save: whether it was a layer
	maxOpen       int    // layers open at once
	maxLayer      int    // pixels of the biggest layer's clip
	images        int    // images drawn
	imageW        int    // the widest and the tallest of them
	imageH        int
}

func (c *countCanvas) DrawImage(src *gfx.Surface, dst gfx.Rect) {
	c.images++
	c.imageW, c.imageH = max(c.imageW, src.W), max(c.imageH, src.H)
	c.Surface.DrawImage(src, dst)
}

// untouched reports whether nothing at all was drawn on c.
func (c *countCanvas) untouched() bool {
	return c.layers == 0 && c.fills == 0 && c.images == 0 && blank(c.Surface)
}

// paintStats paints glyph 1 of f on c as Draw does, and
// returns the counting pass too.
func paintStats(c gfx.Canvas, f *Font, size, x, y float64) (bool, *colorPainter) {
	k := size / f.upem
	xf := gfx.Affine{A: k, D: -k, E: x, F: y}.Then(c.Transform())
	ext, bounded := f.colorExtents(1, size)
	ok, p, _ := colorPaint(c, f, 1, xf, size, gfx.RGB(0, 0, 0), ext, bounded, false, colorMaxWork)
	return ok, p
}

func (c *countCanvas) openLayers() int {
	n := 0
	for _, l := range c.stack {
		if l {
			n++
		}
	}
	return n
}

func (c *countCanvas) Save() { c.stack = append(c.stack, false); c.Surface.Save() }

func (c *countCanvas) SaveLayer(alpha float64, mode gfx.BlendMode) {
	c.layers++
	c.stack = append(c.stack, true)
	c.maxOpen = max(c.maxOpen, c.openLayers())
	r := c.Surface.Clip()
	c.maxLayer = max(c.maxLayer, r.Dx()*r.Dy())
	c.Surface.SaveLayer(alpha, mode)
}

func (c *countCanvas) Restore() {
	if len(c.stack) > 0 {
		c.stack = c.stack[:len(c.stack)-1]
	}
	c.Surface.Restore()
}

func (c *countCanvas) FillRect(r gfx.Rect, p gfx.Paint) { c.fills++; c.Surface.FillRect(r, p) }
func (c *countCanvas) Fill(p *gfx.Path, pt gfx.Paint)   { c.fills++; c.Surface.Fill(p, pt) }

// heapGrowth runs fn and returns the bytes it allocated.
func heapGrowth(fn func()) uint64 {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	fn()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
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

// TestHostileNest is the audit's memory case: 60 nested
// PaintComposites asked for 120 canvas-sized layers at once (3.8 GiB on
// a 3840x2160 surface). Now the glyph is over budget, draws nothing and
// reports false, having made no layer.
func TestHostileNest(t *testing.T) {
	f := hostileFont(t, colrtest.Nest(60))
	s := &countCanvas{Surface: gfx.NewSurface(3840, 2160)}
	var ok bool
	grew := heapGrowth(func() { ok = f.Draw(s, 1, 16, 50, 1000, gfx.RGB(0, 0, 0), nil) })
	if ok {
		t.Error("Draw drew a glyph over budget")
	}
	if !s.untouched() {
		t.Errorf("over budget, still painted: %d layers, %d fills, %d images", s.layers, s.fills, s.images)
	}
	if grew > 16<<20 {
		t.Errorf("allocated %d MiB", grew>>20)
	}
}

// TestHostileLayers is the audit's CPU case: 16320 composites took
// minutes on a 1920x1080 surface. Now the count runs out of budget
// before any pixel is painted, or the glyph is small enough to be
// painted, on a surface its own size.
func TestHostileLayers(t *testing.T) {
	f := hostileFont(t, colrtest.ManyComposites())
	for _, size := range []float64{16, 1000} {
		s := &countCanvas{Surface: gfx.NewSurface(1920, 1080)}
		ok := f.Draw(s, 1, size, 50, 900, gfx.RGB(0, 0, 0), nil)
		t.Logf("%g px: drew %v, %d images", size, ok, s.images)
		if ok {
			// At 16 px every composite is about 300 pixels: 16320 of
			// them are within budget.
			if size != 16 {
				t.Errorf("%g px: drew a glyph over budget", size)
			}
			if s.layers != 0 || s.fills != 0 || s.images != 1 || s.imageW > 32 || s.imageH > 32 {
				t.Errorf("%g px: %d layers, %d fills and %d images up to %dx%d on the canvas; want one small image",
					size, s.layers, s.fills, s.images, s.imageW, s.imageH)
			}
			continue
		}
		if !s.untouched() {
			t.Errorf("%g px: over budget, still painted: %d layers, %d fills, %d images", size, s.layers, s.fills, s.images)
		}
	}
}

// TestGlyphSized checks that a colour glyph is painted on a
// surface its own size and drawn onto the canvas once, whatever the
// canvas's size, and that the limit on open groups holds: 8 nested
// composites are 16 groups, 9 are 18.
func TestGlyphSized(t *testing.T) {
	f := hostileFont(t, colrtest.Nest(8))
	s := &countCanvas{Surface: gfx.NewSurface(3840, 2160)}
	if !f.Draw(s, 1, 16, 50, 1000, gfx.RGB(0, 0, 0), nil) {
		t.Fatal("Draw reported no colour glyph")
	}
	if s.layers != 0 || s.fills != 0 || s.images != 1 {
		t.Errorf("%d layers, %d fills, %d images on the canvas; want one image", s.layers, s.fills, s.images)
	}
	if s.imageW > 32 || s.imageH > 32 {
		t.Errorf("an image of %dx%d pixels for a 16 px glyph", s.imageW, s.imageH)
	}
	if blank(s.Surface) {
		t.Error("nothing drawn")
	}
	f = hostileFont(t, colrtest.Nest(9))
	if f.Draw(gfx.NewSurface(64, 64), 1, 16, 10, 40, gfx.RGB(0, 0, 0), nil) {
		t.Error("18 groups open at once were drawn")
	}
}

// TestCanvasWidth is the review's blocker (B1): gfx rasterizes a
// shape across its whole width on the surface it is drawn on, so a
// glyph painted straight onto a wide canvas cost the canvas's width
// for each of its layers, within any budget that counts the glyph's
// own pixels. The same glyph must cost the same on a 40 px and a
// 3840 px wide canvas: the same count of work, and nothing on the
// canvas but one image the glyph's size.
func TestCanvasWidth(t *testing.T) {
	// A glyph with a small clip box whose layers are four times as
	// wide: main rasterized each across the canvas.
	root, layers := colrtest.Grid(1, 40, colrtest.Scale(0x7FFF, 0x4000, colrtest.Scale(0x7FFF, 0x4000, colrtest.GlyphSolid(1))))
	wide := colrtest.V1Clip(map[uint16][]byte{1: root}, layers, map[uint16][4]int16{1: {100, 0, 200, 700}})
	for _, tc := range []struct {
		name string
		colr []byte
		size float64
		draw bool
	}{
		{"thin, 4 x 255 fills", colrtest.Thin(4, 255, colrtest.Solid()), 1000, true},
		{"thin, 64 x 255 fills", colrtest.Thin(64, 255, colrtest.Solid()), 1000, false},
		{"thin, 64 hue blends", colrtest.Thin(1, 64, colrtest.CompositeMode(colrtest.Solid(), colrtest.Solid(), 24)), 1000, true},
		{"layers wider than the clip box", wide, 300, true},
	} {
		f := hostileFont(t, tc.colr)
		b, ok := f.Bounds(1, tc.size)
		if !ok {
			t.Fatalf("%s: no bounds", tc.name)
		}
		type result struct {
			ok           bool
			work         int64
			imgW, imgH   int
			pix          []byte
			fills, lays  int
			images       int
			boxW, boxH   int
			canvasPixels int
		}
		var res []result
		for _, w := range []int{40, 3840} {
			// The glyph at the canvas's right edge, all of it inside.
			s := &countCanvas{Surface: gfx.NewSurface(w, 2160)}
			x := float64(w-4) - math.Ceil(b.X+b.W)
			y := 2100.0
			ok, p := paintStats(s, f, tc.size, x, y)
			r := result{ok: ok, work: p.work, imgW: s.imageW, imgH: s.imageH, fills: s.fills, lays: s.layers, images: s.images,
				boxW: p.root.Dx(), boxH: p.root.Dy()}
			// The glyph's pixels, for comparing the two canvases.
			for yy := p.root.Min.Y; yy < p.root.Max.Y; yy++ {
				r.pix = append(r.pix, s.Pix[yy*s.Stride+p.root.Min.X*4:][:p.root.Dx()*4]...)
			}
			for yy := 0; yy < s.H; yy++ {
				for xx := 0; xx < s.W; xx++ {
					if s.Pix[yy*s.Stride+xx*4+3] != 0 {
						r.canvasPixels++
					}
				}
			}
			res = append(res, r)
			if ok != tc.draw {
				t.Errorf("%s, %d px canvas: drew %v, want %v (work %d)", tc.name, w, ok, tc.draw, p.work)
			}
			if r.fills != 0 || r.lays != 0 {
				t.Errorf("%s, %d px canvas: %d fills and %d layers on the canvas itself", tc.name, w, r.fills, r.lays)
			}
			if ok && (r.images != 1 || r.imgW != r.boxW || r.imgH != r.boxH) {
				t.Errorf("%s, %d px canvas: %d images up to %dx%d, want one of %dx%d", tc.name, w, r.images, r.imgW, r.imgH, r.boxW, r.boxH)
			}
			if !ok && !s.untouched() {
				t.Errorf("%s, %d px canvas: over budget, still painted", tc.name, w)
			}
			if r.boxW > int(b.W)+4 || r.boxH > int(b.H)+4 {
				t.Errorf("%s, %d px canvas: painted in %dx%d pixels, the glyph is %.0fx%.0f", tc.name, w, r.boxW, r.boxH, b.W, b.H)
			}
		}
		n, w := res[0], res[1]
		t.Logf("%s: work %d, glyph %dx%d px", tc.name, n.work, n.boxW, n.boxH)
		if n.work != w.work || n.work == 0 {
			t.Errorf("%s: work %d on the narrow canvas, %d on the wide one", tc.name, n.work, w.work)
		}
		if n.imgW != w.imgW || n.imgH != w.imgH || n.boxW != w.boxW || n.boxH != w.boxH {
			t.Errorf("%s: painted %dx%d on the narrow canvas, %dx%d on the wide one", tc.name, n.imgW, n.imgH, w.imgW, w.imgH)
		}
		if !bytes.Equal(n.pix, w.pix) || n.canvasPixels != w.canvasPixels {
			t.Errorf("%s: the two canvases differ", tc.name)
		}
		if tc.draw && n.canvasPixels == 0 {
			t.Errorf("%s: nothing drawn", tc.name)
		}
	}
}

// TestHostileOutline is the review's B2: an outline of 26000
// points used by 16320 layers was loaded and flattened for each (27 s
// at 16 px). Now an outline is loaded once per glyph, its edges count
// as work each time it is filled or clipped to, and the segments
// loaded are capped.
func TestHostileOutline(t *testing.T) {
	// Within budget: loaded once for 8 fills and 8 clips, both passes.
	f := parseHostile(t, colrtest.Zigzag(t, colrtest.GridFont(1, 8, colrtest.Glyph(1, colrtest.GlyphSolid(1))), 1, 26000, false))
	s := &countCanvas{Surface: gfx.NewSurface(64, 64)}
	ok, p := paintStats(s, f, 16, 10, 40)
	if !ok || s.images != 1 || blank(s.Surface) {
		t.Errorf("8 layers of a 26000 point outline: drew %v, %d images", ok, s.images)
	}
	if p.segs < 26000 || p.segs > 26002 || len(p.outs) != 1 {
		t.Errorf("loaded %d segments of %d outlines, want the 26000 of one", p.segs, len(p.outs))
	}
	lines := p.outs[1].lines

	// Over budget: the review's font, with a clip box.
	root, layers := colrtest.Grid(64, 255, colrtest.GlyphSolid(1))
	f = parseHostile(t, colrtest.Zigzag(t, colrtest.V1Clip(map[uint16][]byte{1: root}, layers, colrtest.EmClip), 1, 26000, false))
	s = &countCanvas{Surface: gfx.NewSurface(64, 64)}
	ok, p = paintStats(s, f, 16, 10, 40)
	if ok || !s.untouched() {
		t.Errorf("16320 layers of a 26000 point outline: drew %v, %d images", ok, s.images)
	}
	if p.segs > 26002 || len(p.outs) != 1 {
		t.Errorf("loaded %d segments of %d outlines, want the 26000 of one", p.segs, len(p.outs))
	}
	// Curves count as the edges gfx flattens them into: 100 curves
	// blown up 250 times are far more work than 100 lines.
	f = parseHostile(t, colrtest.Zigzag(t, colrtest.V1(map[uint16][]byte{1: colrtest.GlyphSolid(1)}, nil), 1, 200, true))
	_, p = paintStats(gfx.NewSurface(64, 64), f, 16, 10, 40)
	small := p.work
	nest := colrtest.GlyphSolid(1)
	for range 8 {
		nest = colrtest.Scale(0x7FFF, 0x7FFF, nest)
	}
	f = parseHostile(t, colrtest.Zigzag(t, colrtest.V1Clip(map[uint16][]byte{1: nest}, nil, colrtest.EmClip), 1, 200, true))
	_, p = paintStats(gfx.NewSurface(64, 64), f, 16, 10, 40)
	if o := p.outs[1]; o.curves != 100 || p.work < small+colorEdgeWork*100*50 {
		t.Errorf("%d curves blown up cost %d units, %d at their own size", o.curves, p.work, small)
	}

	// Too many segments over the glyphs used: five outlines of 65535
	// points, each within the work budget.
	var paints [][]byte
	for g := uint16(1); g <= 5; g++ {
		paints = append(paints, colrtest.GlyphSolid(g))
	}
	f = parseHostile(t, colrtest.Zigzag(t, colrtest.V1(map[uint16][]byte{1: colrtest.Layers(5, 0)}, paints), 5, 65535, false))
	s = &countCanvas{Surface: gfx.NewSurface(64, 64)}
	ok, p = paintStats(s, f, 16, 10, 40)
	if ok || !s.untouched() || p.segs <= colorMaxSegments || p.work > colorMaxWork {
		t.Errorf("five 65535 point outlines: drew %v, %d segments, work %d", ok, p.segs, p.work)
	}
	if lines != 26000 {
		t.Errorf("the zigzag has %d lines, want 26000", lines)
	}
}

// TestHostileWork checks that the kinds of work that cost more
// than their pixels count for more: each of these fonts is well within
// a budget that counts pixels alone, and none may be painted.
func TestHostileWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		font func() *Font
		size float64
	}{
		{"hue blends of a tall thin glyph", func() *Font {
			return hostileFont(t, colrtest.Thin(4, 255, colrtest.CompositeMode(colrtest.Solid(), colrtest.Solid(), 24)))
		}, 1300},
		{"sweep gradients of 2000 stops", func() *Font {
			return hostileFont(t, colrtest.GridFont(1, 255, colrtest.Glyph(1, colrtest.Sweep(2000))))
		}, 2},
		{"gradients on a 2 px glyph", func() *Font {
			return hostileFont(t, colrtest.GridFont(64, 255, colrtest.Glyph(1, colrtest.Sweep(3))))
		}, 2},
		{"16 linear gradients of 65535 stops out of order", func() *Font {
			return hostileFont(t, colrtest.GridFont(1, 16, colrtest.Glyph(1, colrtest.Linear(65535))))
		}, 2},
		{"a 26000 point outline squeezed to nothing", func() *Font {
			root, layers := colrtest.Grid(64, 255, colrtest.GlyphSolid(1))
			return parseHostile(t, colrtest.Zigzag(t, colrtest.V1Clip(map[uint16][]byte{1: colrtest.Scale(16, 16, root)}, layers, colrtest.EmClip), 1, 26000, false))
		}, 16},
		{"a 26000 point outline stretched tall", func() *Font {
			root, layers := colrtest.Grid(1, 8, colrtest.GlyphSolid(1))
			return parseHostile(t, colrtest.Zigzag(t, colrtest.V1(map[uint16][]byte{1: colrtest.Scale(16, 0x7FFF, root)}, layers), 1, 26000, false))
		}, 1000},
	} {
		s := &countCanvas{Surface: gfx.NewSurface(256, 2200)}
		ok, p := paintStats(s, tc.font(), tc.size, 100, 2100)
		if ok || !s.untouched() {
			t.Errorf("%s: drew %v, work %d", tc.name, ok, p.work)
		}
	}
}

// TestRealFonts checks the budget against the test fonts as they
// are: every colour glyph of colr.ttf (COLR versions 0 and 1) and
// bitmap.ttf (sbix) is painted in colour up to 1000 px with most of the
// budget left, and a glyph too large for it falls back to the outline.
func TestRealFonts(t *testing.T) {
	fg := gfx.RGB(0, 0, 0)
	for _, name := range []string{"colr.ttf", "bitmap.ttf"} {
		f := open(t, name)
		n := 0
		var most int64
		for g := range f.Sfnt().NumGlyphs() {
			id := sfnt.GlyphID(g)
			if !f.IsColorGlyph(id) {
				continue
			}
			n++
			for _, size := range []float64{16, 128, 1000} {
				s := gfx.NewSurface(int(size*1.5)+20, int(size*1.5)+20)
				k := size / f.upem
				ext, bounded := f.colorExtents(id, size)
				ok, p, _ := colorPaint(s, f, id, gfx.Affine{A: k, D: -k, E: 10, F: size * 1.2}, size, fg, ext, bounded, false, colorMaxWork)
				if !ok {
					t.Errorf("%s glyph %d at %g px: not painted, work %d", name, g, size, p.work)
				}
				most = max(most, p.work)
			}
		}
		if n == 0 {
			t.Errorf("%s: no colour glyphs", name)
		}
		t.Logf("%s: %d colour glyphs, the most work %d of %d", name, n, most, colorMaxWork)
		if most > colorMaxWork/4 {
			t.Errorf("%s: a glyph used %d of %d units at 1000 px or less", name, most, colorMaxWork)
		}
	}

	// A glyph of 5000 by 5000 pixels or more is over the budget's
	// 16 Mi pixels: nothing is painted. The canvas only claims to be that
	// big.
	f := open(t, "colr.ttf")
	n := 0
	for g := range f.Sfnt().NumGlyphs() {
		id := sfnt.GlyphID(g)
		b, ok := f.Bounds(id, 1)
		if !ok {
			continue
		}
		n++
		size := 5000 / min(b.W, b.H)
		s := &hugeCanvas{countCanvas: countCanvas{Surface: gfx.NewSurface(64, 64)}, w: int(b.W*size) + 10, h: int(b.H*size) + 10}
		x, y := 5-b.X*size, 5-b.Y*size
		if f.Draw(s, id, size, x, y, fg, nil) || !s.untouched() {
			t.Errorf("glyph %d at %.0f px: painted, %d images", g, size, s.images)
		}
	}
	if n == 0 {
		t.Error("no colour glyph has bounds")
	}
}

// TestUnboundedNothing checks that a colour glyph that paints
// nothing, and so has no bounds, is not costed as a surface the size of
// the canvas: on a canvas of 64 Mi pixels it reports true and draws
// nothing.
func TestUnboundedNothing(t *testing.T) {
	f := hostileFont(t, colrtest.V1(map[uint16][]byte{1: colrtest.Layers(0, 0)}, nil))
	if _, bounded := f.colorExtents(1, 16); bounded {
		t.Fatal("the glyph has bounds")
	}
	s := &hugeCanvas{countCanvas: countCanvas{Surface: gfx.NewSurface(64, 64)}, w: 8192, h: 8192}
	ok, p := paintStats(s, f, 16, 10, 20)
	if !ok || p.drew || !s.untouched() {
		t.Errorf("painted %v, drew %v, work %d, %d images", ok, p.drew, p.work, s.images)
	}
	if !f.Draw(s, 1, 16, 10, 20, gfx.RGB(0, 0, 0), nil) || !s.untouched() {
		t.Error("Draw: not true with nothing drawn")
	}
}

// hugeCanvas is a small surface that says it is w by h pixels.
type hugeCanvas struct {
	countCanvas
	w, h int
}

func (c *hugeCanvas) Size() (w, h int) { return c.w, c.h }

func (c *hugeCanvas) Clip() image.Rectangle { return image.Rect(0, 0, c.w, c.h) }

// FuzzPaint paints glyphs of colr.ttf with a fuzzed COLR table,
// drawn and rasterized. It must not panic, and the canvas state must come back as it
// was.
func FuzzPaint(f *testing.F) {
	b := colrtest.Base(f)
	base := parse(f, b)
	f.Add(colrtest.Table(f, b, "COLR"))
	f.Add(colrtest.Nest(3))
	f.Add(colrtest.Nest(20))
	f.Add(colrtest.V1(map[uint16][]byte{1: colrtest.Composite(colrtest.GlyphSolid(2), colrtest.NestComposite(3, 2)), 2: colrtest.Layers(2, 0)},
		[][]byte{colrtest.GlyphSolid(1), colrtest.Composite(colrtest.GlyphSolid(1), colrtest.GlyphSolid(2))}))
	f.Add(colrtest.Thin(1, 3, colrtest.CompositeMode(colrtest.Solid(), colrtest.Glyph(2, colrtest.Sweep(5)), 24)))
	f.Add(colrtest.V1Clip(map[uint16][]byte{1: colrtest.Scale(0x7FFF, -0x4000, colrtest.Glyph(1, colrtest.Sweep(3)))}, nil, map[uint16][4]int16{1: {100, 0, 200, 700}}))
	n := base.Sfnt().NumGlyphs()
	f.Fuzz(func(t *testing.T, colr []byte) {
		if len(colr) > 1<<16 {
			return
		}
		fo := parse(t, colrtest.SwapTable(t, b, "COLR", colr))
		for g := range min(n, 8) {
			id := sfnt.GlyphID(g)
			fo.Bounds(id, 16)
			s := gfx.NewSurface(48, 48)
			s.Translate(3, 2)
			m := s.Transform()
			clip := s.Clip()
			fo.Draw(s, id, 16, 4, 30, gfx.RGB(10, 20, 30), nil)
			if s.Transform() != m || s.Clip() != clip {
				t.Fatalf("glyph %d: canvas state changed", g)
			}
			fo.Rasterize(id, 13, 0.25, gfx.RGB(10, 20, 30), 512, nil)
			s.Rotate(0.2)
			fo.Draw(s, id, 20, 4, 30, gfx.RGB(10, 20, 30), nil)
		}
	})
}
