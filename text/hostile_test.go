package text

import (
	"bytes"
	"encoding/binary"
	"image"
	"math"
	"os"
	"runtime"
	"sort"
	"testing"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// Hostile COLR v1 fonts (radui-go #77): a small COLR table that asks for
// minutes of pixel work or gigabytes of layers per glyph. The fonts are
// testdata/colr.ttf with its COLR table swapped, and for the outline
// tests its glyf table too.

// swapTable returns the sfnt font b with table tag replaced by data.
func swapTable(tb testing.TB, b []byte, tag string, data []byte) []byte {
	tb.Helper()
	if len(b) < 12 {
		tb.Fatal("swapTable: short font")
	}
	n := int(binary.BigEndian.Uint16(b[4:]))
	if len(b) < 12+16*n {
		tb.Fatal("swapTable: short table directory")
	}
	type table struct {
		tag  string
		data []byte
	}
	var ts []table
	for i := range n {
		r := b[12+16*i:]
		t := string(r[:4])
		off, size := binary.BigEndian.Uint32(r[8:]), binary.BigEndian.Uint32(r[12:])
		if uint64(off)+uint64(size) > uint64(len(b)) {
			tb.Fatalf("swapTable: table %q out of range", t)
		}
		d := b[off : off+size]
		if t == tag {
			d = data
		}
		ts = append(ts, table{t, d})
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].tag < ts[j].tag })
	out := append([]byte(nil), b[:12]...)
	out = append(out, make([]byte, 16*n)...)
	for i, t := range ts {
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		r := out[12+16*i:]
		copy(r, t.tag)
		var sum uint32
		for k := 0; k < len(t.data); k += 4 {
			var w [4]byte
			copy(w[:], t.data[k:])
			sum += binary.BigEndian.Uint32(w[:])
		}
		binary.BigEndian.PutUint32(r[4:], sum)
		binary.BigEndian.PutUint32(r[8:], uint32(len(out)))
		binary.BigEndian.PutUint32(r[12:], uint32(len(t.data)))
		out = append(out, t.data...)
	}
	return out
}

// colrV1 builds a COLR version 1 table from base glyph paints and a
// layer list; offsets inside each paint are relative to the paint, as
// in radlib-go font/color's hostile tests.
func colrV1(base map[uint16][]byte, layers [][]byte) []byte {
	out := make([]byte, 34)
	binary.BigEndian.PutUint16(out[0:], 1)
	binary.BigEndian.PutUint32(out[14:], uint32(len(out))) // BaseGlyphList
	var gids []uint16
	for g := range base {
		gids = append(gids, g)
	}
	sort.Slice(gids, func(i, j int) bool { return gids[i] < gids[j] })
	bl := make([]byte, 4+6*len(gids))
	binary.BigEndian.PutUint32(bl, uint32(len(gids)))
	for i, g := range gids {
		binary.BigEndian.PutUint16(bl[4+6*i:], g)
		binary.BigEndian.PutUint32(bl[4+6*i+2:], uint32(len(bl)))
		bl = append(bl, base[g]...)
	}
	out = append(out, bl...)
	binary.BigEndian.PutUint32(out[18:], uint32(len(out))) // LayerList
	ll := make([]byte, 4+4*len(layers))
	binary.BigEndian.PutUint32(ll, uint32(len(layers)))
	for i, p := range layers {
		binary.BigEndian.PutUint32(ll[4+4*i:], uint32(len(ll)))
		ll = append(ll, p...)
	}
	return append(out, ll...)
}

// colrClip is colrV1 with a clip box, in font units, for the base
// glyphs in clips.
func colrClip(base map[uint16][]byte, layers [][]byte, clips map[uint16][4]int16) []byte {
	out := colrV1(base, layers)
	binary.BigEndian.PutUint32(out[22:], uint32(len(out))) // ClipList
	var gids []uint16
	for g := range clips {
		gids = append(gids, g)
	}
	sort.Slice(gids, func(i, j int) bool { return gids[i] < gids[j] })
	cl := make([]byte, 5+7*len(gids))
	cl[0] = 1
	binary.BigEndian.PutUint32(cl[1:], uint32(len(gids)))
	for i, g := range gids {
		r := cl[5+7*i:]
		binary.BigEndian.PutUint16(r, g)
		binary.BigEndian.PutUint16(r[2:], g)
		n := len(cl)
		r[4], r[5], r[6] = byte(n>>16), byte(n>>8), byte(n)
		cl = append(cl, 1) // ClipBox format 1
		for _, v := range clips[g] {
			cl = binary.BigEndian.AppendUint16(cl, uint16(v))
		}
	}
	return append(out, cl...)
}

// solid is PaintSolid(palette index 0), which fills the clip.
func solid() []byte { return []byte{2, 0, 0, 0x40, 0} }

// glyphPaint is PaintGlyph(g) over paint.
func glyphPaint(g uint16, paint []byte) []byte {
	return append([]byte{10, 0, 0, 6, byte(g >> 8), byte(g)}, paint...)
}

// glyphSolid is PaintGlyph(g) over PaintSolid(palette index 0).
func glyphSolid(g uint16) []byte { return glyphPaint(g, solid()) }

// scaled is PaintScale(paint) by sx and sy, in 1/16384ths.
func scaled(sx, sy int16, paint []byte) []byte {
	out := []byte{16, 0, 0, 8, byte(uint16(sx) >> 8), byte(sx), byte(uint16(sy) >> 8), byte(sy)}
	return append(out, paint...)
}

// sweep is PaintSweepGradient around the middle of the em with n stops.
func sweep(n int) []byte {
	out := []byte{8, 0, 0, 12, 1, 0xF4, 1, 0xF4, 0, 0, 0x40, 0} // centre (500, 500), half a turn
	out = append(out, 1, byte(n>>8), byte(n))                   // ColorLine: repeat, n stops
	for i := range n {
		o := i * 16384 / n
		out = append(out, byte(o>>8), byte(o), 0, byte(i&1), 0x40, 0)
	}
	return out
}

// linear is PaintLinearGradient across the em with n stops, out of
// order.
func linear(n int) []byte {
	out := []byte{4, 0, 0, 16, 0, 0, 0, 0, 3, 0xE8, 0, 0, 0, 0, 3, 0xE8} // (0, 0) to (1000, 0), (0, 1000)
	out = append(out, 0, byte(n>>8), byte(n))                            // ColorLine: pad, n stops
	for i := range n {
		o := (i * 7919 % n) * 16384 / n
		out = append(out, byte(o>>8), byte(o), 0, byte(i&1), 0x40, 0)
	}
	return out
}

// composite is PaintComposite(source, SrcOver, backdrop).
func composite(src, backdrop []byte) []byte { return compositeMode(src, backdrop, 3) }

// compositeMode is PaintComposite(source, mode, backdrop); mode 24 is
// the hue blend.
func compositeMode(src, backdrop []byte, mode byte) []byte {
	out := []byte{32, 0, 0, byte(8 + len(src)), mode, 0, 0, 8}
	return append(append(out, src...), backdrop...)
}

// nestComposite is depth PaintComposites nested in their backdrops.
func nestComposite(g uint16, depth int) []byte {
	a := glyphSolid(g)
	if depth == 0 {
		return a
	}
	// The offsets are 24-bit; the nest stays well under that.
	out := []byte{32, 0, 0, byte(8 + len(a)), 3, 0, 0, 8}
	return append(append(out, a...), nestComposite(g, depth-1)...)
}

// colrLayers is PaintColrLayers(n layers from first).
func colrLayers(n uint8, first uint32) []byte {
	return []byte{1, n, byte(first >> 24), byte(first >> 16), byte(first >> 8), byte(first)}
}

// hostileNest is base glyph 1 as depth nested PaintComposites.
func hostileNest(depth int) []byte {
	return colrV1(map[uint16][]byte{1: nestComposite(1, depth)}, nil)
}

// grid returns a paint that is paint outer x inner times over (inner at
// most 255), and the layer list it needs: with 64 x 255 it is 16320
// paints, the most radlib's walk allows.
func grid(outer, inner int, paint []byte) (root []byte, layers [][]byte) {
	for range outer {
		layers = append(layers, colrLayers(uint8(inner), uint32(outer)))
	}
	for range inner {
		layers = append(layers, paint)
	}
	return colrLayers(uint8(outer), 0), layers
}

// hostileGrid is base glyph 1 as outer x inner times paint.
func hostileGrid(outer, inner int, paint []byte) []byte {
	root, layers := grid(outer, inner, paint)
	return colrV1(map[uint16][]byte{1: root}, layers)
}

// emClip is a clip box of the whole em for glyph 1. With it radlib
// takes the glyph's bounds from the box; without, it walks the paint
// for them, and that walk is the slow part of a test of many layers of
// a big outline.
var emClip = map[uint16][4]int16{1: {0, 0, 1000, 1000}}

// hostileLayers is base glyph 1 as 16320 PaintComposites.
func hostileLayers() []byte {
	return hostileGrid(64, 255, composite(glyphSolid(1), glyphSolid(1)))
}

// hostileThin is the review's glyph: glyph 1 squeezed to a thousandth
// of its width and stretched to twice its height, as a clip that outer
// x inner paints fill. At 1300 px it is about 1.3 by 2070 pixels.
func hostileThin(outer, inner int, paint []byte) []byte {
	root, layers := grid(outer, inner, paint)
	return colrV1(map[uint16][]byte{1: scaled(16, 0x7F5C, glyphPaint(1, root))}, layers)
}

func hostileFont(tb testing.TB, colr []byte) *Font {
	tb.Helper()
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		tb.Fatal(err)
	}
	return parseHostile(tb, swapTable(tb, b, "COLR", colr))
}

func parseHostile(tb testing.TB, b []byte) *Font {
	tb.Helper()
	f, err := Parse(b)
	if err != nil {
		tb.Fatal(err)
	}
	if !f.IsColorGlyph(1) {
		tb.Fatal("glyph 1 is not a colour glyph")
	}
	return f
}

// zigzagFont is colr.ttf with COLR table colr and the outlines of
// glyphs first to last (from 1) replaced by a zigzag of n points each
// across the em, as lines or, with curve set, as n/2 curves. The loca
// table becomes the long format, which is what lets a glyph have 65535
// points.
func zigzagFont(tb testing.TB, colr []byte, last, n int, curve bool) *Font {
	tb.Helper()
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		tb.Fatal(err)
	}
	glyf, loca, head := tableOf(tb, b, "glyf"), tableOf(tb, b, "loca"), tableOf(tb, b, "head")
	var offs []uint32
	if binary.BigEndian.Uint16(head[50:]) == 1 {
		for i := 0; i+4 <= len(loca); i += 4 {
			offs = append(offs, binary.BigEndian.Uint32(loca[i:]))
		}
	} else {
		for i := 0; i+2 <= len(loca); i += 2 {
			offs = append(offs, 2*uint32(binary.BigEndian.Uint16(loca[i:])))
		}
	}
	if last+1 >= len(offs) {
		tb.Fatalf("zigzagFont: the font has %d glyphs", len(offs)-1)
	}
	// One contour: the header and box, the last point's index, no
	// instructions, a flag a point, then the x and the y deltas.
	i16 := func(g []byte, v int) []byte { return binary.BigEndian.AppendUint16(g, uint16(int16(v))) }
	g := []byte{0, 1}
	for _, v := range []int{0, 0, 1000, 1000, n - 1, 0} {
		g = i16(g, v)
	}
	for i := range n {
		on := byte(1)
		if curve && i&1 == 1 {
			on = 0
		}
		g = append(g, on)
	}
	x := 0
	for i := range n {
		nx := i * 7 % 1000
		g = i16(g, nx-x)
		x = nx
	}
	for i := range n {
		// Up on odd points: the delta from the point before.
		if i == 0 {
			g = i16(g, 0)
		} else if i&1 == 1 {
			g = i16(g, 1000)
		} else {
			g = i16(g, -1000)
		}
	}
	for len(g)%4 != 0 {
		g = append(g, 0)
	}
	var ng, nl []byte
	for i := 0; i+1 < len(offs); i++ {
		nl = binary.BigEndian.AppendUint32(nl, uint32(len(ng)))
		if i >= 1 && i <= last {
			ng = append(ng, g...)
			continue
		}
		ng = append(ng, glyf[offs[i]:offs[i+1]]...)
		for len(ng)%4 != 0 {
			ng = append(ng, 0)
		}
	}
	nl = binary.BigEndian.AppendUint32(nl, uint32(len(ng)))
	nh := append([]byte(nil), head...)
	binary.BigEndian.PutUint16(nh[50:], 1)
	b = swapTable(tb, b, "COLR", colr)
	b = swapTable(tb, b, "glyf", ng)
	b = swapTable(tb, b, "loca", nl)
	return parseHostile(tb, swapTable(tb, b, "head", nh))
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

// paintStats paints glyph 1 of f on c as DrawColorGlyph does, and
// returns the counting pass too.
func paintStats(c gfx.Canvas, f *Font, size, x, y float64) (bool, *colorPainter) {
	k := size / f.upem
	xf := gfx.Affine{A: k, D: -k, E: x, F: y}.Then(c.Transform())
	ext, bounded := f.colorExtents(1, size)
	return colorPaint(c, f, 1, xf, size, gfx.RGB(0, 0, 0), ext, bounded, false)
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

// TestColorHostileNest is the audit's memory case: 60 nested
// PaintComposites asked for 120 canvas-sized layers at once (3.8 GiB on
// a 3840x2160 surface). Now the glyph is over budget, draws nothing and
// reports false, having made no layer.
func TestColorHostileNest(t *testing.T) {
	f := hostileFont(t, hostileNest(60))
	s := &countCanvas{Surface: gfx.NewSurface(3840, 2160)}
	var ok bool
	grew := heapGrowth(func() { ok = f.DrawColorGlyph(s, 1, 16, 50, 1000, gfx.RGB(0, 0, 0)) })
	if ok {
		t.Error("DrawColorGlyph drew a glyph over budget")
	}
	if !s.untouched() {
		t.Errorf("over budget, still painted: %d layers, %d fills, %d images", s.layers, s.fills, s.images)
	}
	if grew > 16<<20 {
		t.Errorf("allocated %d MiB", grew>>20)
	}
}

// TestColorHostileLayers is the audit's CPU case: 16320 composites took
// minutes on a 1920x1080 surface. Now the count runs out of budget
// before any pixel is painted, or the glyph is small enough to be
// painted, on a surface its own size.
func TestColorHostileLayers(t *testing.T) {
	f := hostileFont(t, hostileLayers())
	for _, size := range []float64{16, 1000} {
		s := &countCanvas{Surface: gfx.NewSurface(1920, 1080)}
		ok := f.DrawColorGlyph(s, 1, size, 50, 900, gfx.RGB(0, 0, 0))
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

// TestColorGlyphSized checks that a colour glyph is painted on a
// surface its own size and drawn onto the canvas once, whatever the
// canvas's size, and that the limit on open groups holds: 8 nested
// composites are 16 groups, 9 are 18.
func TestColorGlyphSized(t *testing.T) {
	f := hostileFont(t, hostileNest(8))
	s := &countCanvas{Surface: gfx.NewSurface(3840, 2160)}
	if !f.DrawColorGlyph(s, 1, 16, 50, 1000, gfx.RGB(0, 0, 0)) {
		t.Fatal("DrawColorGlyph reported no colour glyph")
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
	f = hostileFont(t, hostileNest(9))
	if f.DrawColorGlyph(gfx.NewSurface(64, 64), 1, 16, 10, 40, gfx.RGB(0, 0, 0)) {
		t.Error("18 groups open at once were drawn")
	}
}

// TestColorCanvasWidth is the review's blocker (B1): gfx rasterizes a
// shape across its whole width on the surface it is drawn on, so a
// glyph painted straight onto a wide canvas cost the canvas's width
// for each of its layers, within any budget that counts the glyph's
// own pixels. The same glyph must cost the same on a 40 px and a
// 3840 px wide canvas: the same count of work, and nothing on the
// canvas but one image the glyph's size.
func TestColorCanvasWidth(t *testing.T) {
	// A glyph with a small clip box whose layers are four times as
	// wide: main rasterized each across the canvas.
	root, layers := grid(1, 40, scaled(0x7FFF, 0x4000, scaled(0x7FFF, 0x4000, glyphSolid(1))))
	wide := colrClip(map[uint16][]byte{1: root}, layers, map[uint16][4]int16{1: {100, 0, 200, 700}})
	for _, tc := range []struct {
		name string
		colr []byte
		size float64
		draw bool
	}{
		{"thin, 4 x 255 fills", hostileThin(4, 255, solid()), 1000, true},
		{"thin, 64 x 255 fills", hostileThin(64, 255, solid()), 1000, false},
		{"thin, 64 hue blends", hostileThin(1, 64, compositeMode(solid(), solid(), 24)), 1000, true},
		{"layers wider than the clip box", wide, 300, true},
	} {
		f := hostileFont(t, tc.colr)
		b, ok := f.ColorGlyphBounds(1, tc.size)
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

// TestColorHostileOutline is the review's B2: an outline of 26000
// points used by 16320 layers was loaded and flattened for each (27 s
// at 16 px). Now an outline is loaded once per glyph, its edges count
// as work each time it is filled or clipped to, and the segments
// loaded are capped.
func TestColorHostileOutline(t *testing.T) {
	fg := gfx.RGB(0, 0, 0)
	// Within budget: loaded once for 8 fills and 8 clips, both passes.
	f := zigzagFont(t, hostileGrid(1, 8, glyphPaint(1, glyphSolid(1))), 1, 26000, false)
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
	root, layers := grid(64, 255, glyphSolid(1))
	f = zigzagFont(t, colrClip(map[uint16][]byte{1: root}, layers, emClip), 1, 26000, false)
	s = &countCanvas{Surface: gfx.NewSurface(64, 64)}
	ok, p = paintStats(s, f, 16, 10, 40)
	if ok || !s.untouched() {
		t.Errorf("16320 layers of a 26000 point outline: drew %v, %d images", ok, s.images)
	}
	if p.segs > 26002 || len(p.outs) != 1 {
		t.Errorf("loaded %d segments of %d outlines, want the 26000 of one", p.segs, len(p.outs))
	}
	// Both of the Renderer's paths fill the outline instead.
	for _, rotate := range []bool{false, true} {
		s = &countCanvas{Surface: gfx.NewSurface(64, 64)}
		if rotate {
			s.Rotate(0.1)
		}
		NewRenderer().DrawRun(s, Run{Size: 16, Glyphs: []Glyph{{Font: f, ID: 1}}}, 10, 40, fg)
		if s.images != 0 || s.layers != 0 || s.fills > 1 || blank(s.Surface) {
			t.Errorf("rotated %v: %d images, %d layers, %d fills; want the outline only", rotate, s.images, s.layers, s.fills)
		}
	}

	// Curves count as the edges gfx flattens them into: 100 curves
	// blown up 250 times are far more work than 100 lines.
	f = zigzagFont(t, colrV1(map[uint16][]byte{1: glyphSolid(1)}, nil), 1, 200, true)
	_, p = paintStats(gfx.NewSurface(64, 64), f, 16, 10, 40)
	small := p.work
	nest := glyphSolid(1)
	for range 8 {
		nest = scaled(0x7FFF, 0x7FFF, nest)
	}
	f = zigzagFont(t, colrClip(map[uint16][]byte{1: nest}, nil, emClip), 1, 200, true)
	_, p = paintStats(gfx.NewSurface(64, 64), f, 16, 10, 40)
	if o := p.outs[1]; o.curves != 100 || p.work < small+colorEdgeWork*100*50 {
		t.Errorf("%d curves blown up cost %d units, %d at their own size", o.curves, p.work, small)
	}

	// Too many segments over the glyphs used: five outlines of 65535
	// points, each within the work budget.
	var paints [][]byte
	for g := uint16(1); g <= 5; g++ {
		paints = append(paints, glyphSolid(g))
	}
	f = zigzagFont(t, colrV1(map[uint16][]byte{1: colrLayers(5, 0)}, paints), 5, 65535, false)
	s = &countCanvas{Surface: gfx.NewSurface(64, 64)}
	ok, p = paintStats(s, f, 16, 10, 40)
	if ok || !s.untouched() || p.segs <= colorMaxSegments || p.work > colorMaxWork {
		t.Errorf("five 65535 point outlines: drew %v, %d segments, work %d", ok, p.segs, p.work)
	}
	if lines != 26000 {
		t.Errorf("the zigzag has %d lines, want 26000", lines)
	}
}

// TestColorHostileWork checks that the kinds of work that cost more
// than their pixels count for more: each of these fonts is well within
// a budget that counts pixels alone, and none may be painted.
func TestColorHostileWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		font func() *Font
		size float64
	}{
		{"hue blends of a tall thin glyph", func() *Font {
			return hostileFont(t, hostileThin(4, 255, compositeMode(solid(), solid(), 24)))
		}, 1300},
		{"sweep gradients of 2000 stops", func() *Font {
			return hostileFont(t, hostileGrid(1, 255, glyphPaint(1, sweep(2000))))
		}, 2},
		{"gradients on a 2 px glyph", func() *Font {
			return hostileFont(t, hostileGrid(64, 255, glyphPaint(1, sweep(3))))
		}, 2},
		{"16 linear gradients of 65535 stops out of order", func() *Font {
			return hostileFont(t, hostileGrid(1, 16, glyphPaint(1, linear(65535))))
		}, 2},
		{"a 26000 point outline squeezed to nothing", func() *Font {
			root, layers := grid(64, 255, glyphSolid(1))
			return zigzagFont(t, colrClip(map[uint16][]byte{1: scaled(16, 16, root)}, layers, emClip), 1, 26000, false)
		}, 16},
		{"a 26000 point outline stretched tall", func() *Font {
			root, layers := grid(1, 8, glyphSolid(1))
			return zigzagFont(t, colrV1(map[uint16][]byte{1: scaled(16, 0x7FFF, root)}, layers), 1, 26000, false)
		}, 1000},
	} {
		s := &countCanvas{Surface: gfx.NewSurface(256, 2200)}
		ok, p := paintStats(s, tc.font(), tc.size, 100, 2100)
		if ok || !s.untouched() {
			t.Errorf("%s: drew %v, work %d", tc.name, ok, p.work)
		}
	}
}

// TestColorRealFonts checks the budget against the test fonts as they
// are: every colour glyph of colr.ttf (COLR versions 0 and 1) and
// bitmap.ttf (sbix) is painted in colour up to 1000 px with most of the
// budget left, and a glyph too large for it falls back to the outline.
func TestColorRealFonts(t *testing.T) {
	fg := gfx.RGB(0, 0, 0)
	for _, name := range []string{"colr.ttf", "bitmap.ttf"} {
		f, err := Open("testdata/"+name, 0)
		if err != nil {
			t.Fatal(err)
		}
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
				ok, p := colorPaint(s, f, id, gfx.Affine{A: k, D: -k, E: 10, F: size * 1.2}, size, fg, ext, bounded, false)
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
	// 16 Mi pixels: nothing is painted and the Renderer fills the
	// outline. The canvas only claims to be that big.
	f, err := Open("testdata/colr.ttf", 0)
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
		s := &hugeCanvas{countCanvas: countCanvas{Surface: gfx.NewSurface(64, 64)}, w: int(b.W*size) + 10, h: int(b.H*size) + 10}
		x, y := 5-b.X*size, 5-b.Y*size
		if f.DrawColorGlyph(s, id, size, x, y, fg) || !s.untouched() {
			t.Errorf("glyph %d at %.0f px: painted, %d images", g, size, s.images)
		}
		NewRenderer().DrawRun(s, Run{Size: size, Glyphs: []Glyph{{Font: f, ID: id}}}, x, y, fg)
		if s.images != 0 || s.layers != 0 {
			t.Errorf("glyph %d at %.0f px: the Renderer drew %d images and %d layers", g, size, s.images, s.layers)
		}
	}
	if n == 0 {
		t.Error("no colour glyph has bounds")
	}
}

// TestColorUnboundedNothing checks that a colour glyph that paints
// nothing, and so has no bounds, is not costed as a surface the size of
// the canvas: on a canvas of 64 Mi pixels it reports true and draws
// nothing.
func TestColorUnboundedNothing(t *testing.T) {
	f := hostileFont(t, colrV1(map[uint16][]byte{1: colrLayers(0, 0)}, nil))
	if _, bounded := f.colorExtents(1, 16); bounded {
		t.Fatal("the glyph has bounds")
	}
	s := &hugeCanvas{countCanvas: countCanvas{Surface: gfx.NewSurface(64, 64)}, w: 8192, h: 8192}
	ok, p := paintStats(s, f, 16, 10, 20)
	if !ok || p.drew || !s.untouched() {
		t.Errorf("painted %v, drew %v, work %d, %d images", ok, p.drew, p.work, s.images)
	}
	if !f.DrawColorGlyph(s, 1, 16, 10, 20, gfx.RGB(0, 0, 0)) || !s.untouched() {
		t.Error("DrawColorGlyph: not true with nothing drawn")
	}
}

// hugeCanvas is a small surface that says it is w by h pixels.
type hugeCanvas struct {
	countCanvas
	w, h int
}

func (c *hugeCanvas) Size() (w, h int) { return c.w, c.h }

func (c *hugeCanvas) Clip() image.Rectangle { return image.Rect(0, 0, c.w, c.h) }

// FuzzColorPaint paints glyphs of colr.ttf with a fuzzed COLR table,
// with the exported painter and the Renderer, cached and painted in
// place. It must not panic, and the canvas state must come back as it
// was.
func FuzzColorPaint(f *testing.F) {
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		f.Fatal(err)
	}
	base, err := Parse(b)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(tableOf(f, b, "COLR"))
	f.Add(hostileNest(3))
	f.Add(hostileNest(20))
	f.Add(colrV1(map[uint16][]byte{1: composite(glyphSolid(2), nestComposite(3, 2)), 2: colrLayers(2, 0)},
		[][]byte{glyphSolid(1), composite(glyphSolid(1), glyphSolid(2))}))
	f.Add(hostileThin(1, 3, compositeMode(solid(), glyphPaint(2, sweep(5)), 24)))
	f.Add(colrClip(map[uint16][]byte{1: scaled(0x7FFF, -0x4000, glyphPaint(1, sweep(3)))}, nil, map[uint16][4]int16{1: {100, 0, 200, 700}}))
	n := base.Sfnt().NumGlyphs()
	f.Fuzz(func(t *testing.T, colr []byte) {
		if len(colr) > 1<<16 {
			return
		}
		fo, err := Parse(swapTable(t, b, "COLR", colr))
		if err != nil {
			return
		}
		r := NewRenderer()
		for g := range min(n, 8) {
			id := sfnt.GlyphID(g)
			fo.ColorGlyphBounds(id, 16)
			s := gfx.NewSurface(48, 48)
			s.Translate(3, 2)
			m := s.Transform()
			clip := s.Clip()
			fo.DrawColorGlyph(s, id, 16, 4, 30, gfx.RGB(10, 20, 30))
			if s.Transform() != m || s.Clip() != clip {
				t.Fatalf("glyph %d: canvas state changed", g)
			}
			r.DrawRun(s, Run{Size: 13, Glyphs: []Glyph{{Font: fo, ID: id}}}, 4, 30, gfx.RGB(10, 20, 30))
			// Rotated: painted in place, or the outline if over budget.
			s.Rotate(0.2)
			r.DrawRun(s, Run{Size: 20, Glyphs: []Glyph{{Font: fo, ID: id}}}, 4, 30, gfx.RGB(10, 20, 30))
		}
	})
}

// tableOf returns table tag of the sfnt font b.
func tableOf(tb testing.TB, b []byte, tag string) []byte {
	tb.Helper()
	n := int(binary.BigEndian.Uint16(b[4:]))
	for i := range n {
		r := b[12+16*i:]
		if string(r[:4]) == tag {
			off, size := binary.BigEndian.Uint32(r[8:]), binary.BigEndian.Uint32(r[12:])
			return b[off : off+size]
		}
	}
	tb.Fatalf("no %s table", tag)
	return nil
}
