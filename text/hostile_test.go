package text

import (
	"encoding/binary"
	"os"
	"runtime"
	"sort"
	"testing"

	"git.radon.win/radon/radlib-go/font/sfnt"
	"git.radon.win/radon/radui-go/gfx"
)

// Hostile COLR v1 fonts (radui-go #77): a small COLR table that asks for
// minutes of pixel work or gigabytes of layers per glyph. The fonts are
// testdata/colr.ttf with its COLR table swapped.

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

// glyphSolid is PaintGlyph(g) over PaintSolid(palette index 0).
func glyphSolid(g uint16) []byte {
	return []byte{10, 0, 0, 6, byte(g >> 8), byte(g), 2, 0, 0, 0x40, 0}
}

// composite is PaintComposite(source, SrcOver, backdrop).
func composite(src, backdrop []byte) []byte {
	out := []byte{32, 0, 0, byte(8 + len(src)), 3, 0, 0, 8}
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

// hostileLayers is base glyph 1 as 64 layers of 255 layers of one
// PaintComposite each: 16320 composites, the most radlib's walk allows.
func hostileLayers() []byte {
	var layers [][]byte
	for range 64 {
		layers = append(layers, colrLayers(255, 64))
	}
	for range 255 {
		layers = append(layers, composite(glyphSolid(1), glyphSolid(1)))
	}
	return colrV1(map[uint16][]byte{1: colrLayers(64, 0)}, layers)
}

func hostileFont(tb testing.TB, colr []byte) *Font {
	tb.Helper()
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		tb.Fatal(err)
	}
	f, err := Parse(swapTable(tb, b, "COLR", colr))
	if err != nil {
		tb.Fatal(err)
	}
	if !f.IsColorGlyph(1) {
		tb.Fatal("glyph 1 is not a colour glyph")
	}
	return f
}

// countCanvas is a Surface that counts what the colour painter does to
// it and the largest clip a layer was made under.
type countCanvas struct {
	*gfx.Surface
	layers, fills int
	stack         []bool // per Save: whether it was a layer
	maxOpen       int    // layers open at once
	maxLayer      int    // pixels of the biggest layer's clip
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
	if s.layers != 0 || s.fills != 0 || !blank(s.Surface) {
		t.Errorf("over budget, still painted: %d layers, %d fills", s.layers, s.fills)
	}
	if grew > 16<<20 {
		t.Errorf("allocated %d MiB", grew>>20)
	}
}

// TestColorHostileLayers is the audit's CPU case: 16320 composites took
// minutes on a 1920x1080 surface. Now the count runs out of budget
// before any pixel is painted.
func TestColorHostileLayers(t *testing.T) {
	f := hostileFont(t, hostileLayers())
	for _, size := range []float64{16, 1000} {
		s := &countCanvas{Surface: gfx.NewSurface(1920, 1080)}
		ok := f.DrawColorGlyph(s, 1, size, 50, 900, gfx.RGB(0, 0, 0))
		t.Logf("%g px: drew %v, %d layers, %d fills", size, ok, s.layers, s.fills)
		if ok {
			// At 16 px every composite is about 300 pixels: 16320 of
			// them are within budget, and each is glyph-sized.
			if size != 16 {
				t.Errorf("%g px: drew a glyph over budget", size)
			}
			if s.maxLayer > 32*32 {
				t.Errorf("%g px: a layer of %d pixels for a 16 px glyph", size, s.maxLayer)
			}
			continue
		}
		if s.layers != 0 || s.fills != 0 || !blank(s.Surface) {
			t.Errorf("%g px: over budget, still painted: %d layers, %d fills", size, s.layers, s.fills)
		}
	}
}

// TestColorLayersGlyphSized checks that a colour glyph's groups are the
// glyph's size, not the canvas's, and that a glyph within budget still
// paints: 7 nested composites (14 groups) on a 4K canvas.
func TestColorLayersGlyphSized(t *testing.T) {
	f := hostileFont(t, hostileNest(7))
	s := &countCanvas{Surface: gfx.NewSurface(3840, 2160)}
	if !f.DrawColorGlyph(s, 1, 16, 50, 1000, gfx.RGB(0, 0, 0)) {
		t.Fatal("DrawColorGlyph reported no colour glyph")
	}
	if s.layers != 14 || s.maxOpen != 14 {
		t.Errorf("%d layers, %d open at once; want 14", s.layers, s.maxOpen)
	}
	if s.maxLayer > 32*32 {
		t.Errorf("a layer of %d pixels for a 16 px glyph", s.maxLayer)
	}
	if blank(s.Surface) {
		t.Error("nothing drawn")
	}
	// 9 nested composites are 18 groups: over budget.
	f = hostileFont(t, hostileNest(9))
	if f.DrawColorGlyph(gfx.NewSurface(64, 64), 1, 16, 10, 40, gfx.RGB(0, 0, 0)) {
		t.Error("18 groups open at once were drawn")
	}
}

// TestColorHostileRenderer checks that the Renderer fills the outline of
// a glyph over the colour budget, both cached (small) and painted in
// place (too big to cache, or rotated), in the text colour only.
func TestColorHostileRenderer(t *testing.T) {
	f := hostileFont(t, hostileNest(60))
	fg := gfx.RGB(0x20, 0x30, 0x40)
	run := Run{Size: 0, Glyphs: []Glyph{{Font: f, ID: 1}}}
	for _, tc := range []struct {
		size   float64
		rotate bool
	}{{16, false}, {400, false}, {700, false}, {40, true}} {
		run.Size = tc.size
		s := gfx.NewSurface(int(tc.size*2)+40, int(tc.size*2)+40)
		if tc.rotate {
			s.Rotate(0.1)
		}
		r := NewRenderer()
		r.DrawRun(s, run, 10, tc.size+10, fg)
		if blank(s) {
			t.Errorf("%g px: the outline was not drawn", tc.size)
		}
		for i := 0; i < len(s.Pix); i += 4 {
			if a := s.Pix[i+3]; a != 0 {
				// Premultiplied B, G, R: the text colour at coverage a.
				want := [3]int{0x40, 0x30, 0x20}
				for k := range 3 {
					if d := int(s.Pix[i+k]) - want[k]*int(a)/255; d < -1 || d > 1 {
						t.Fatalf("%g px: pixel %v is not the text colour", tc.size, s.Pix[i:i+4])
					}
				}
			}
		}
	}
}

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
