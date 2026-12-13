package color

import (
	"encoding/binary"
	stdcolor "image/color"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
)

// checkPainter counts calls and checks that pushes and pops match.
type checkPainter struct {
	t                         testing.TB
	transforms, clips, groups int
	calls                     int
	stops                     int
}

func (c *checkPainter) PushTransform(_, _, _, _, _, _ float32) { c.calls++; c.transforms++ }
func (c *checkPainter) PopTransform() {
	c.calls++
	if c.transforms--; c.transforms < 0 {
		c.t.Fatal("unbalanced PopTransform")
	}
}
func (c *checkPainter) ColorGlyph(sfnt.GlyphID) bool    { c.calls++; return false }
func (c *checkPainter) PushClipGlyph(sfnt.GlyphID)      { c.calls++; c.clips++ }
func (c *checkPainter) PushClipRect(_, _, _, _ float32) { c.calls++; c.clips++ }
func (c *checkPainter) PopClip() {
	c.calls++
	if c.clips--; c.clips < 0 {
		c.t.Fatal("unbalanced PopClip")
	}
}
func (c *checkPainter) Color(stdcolor.NRGBA, bool)                             { c.calls++ }
func (c *checkPainter) FillGlyph(sfnt.GlyphID, stdcolor.NRGBA, bool)           { c.calls++ }
func (c *checkPainter) Image(Image) bool                                       { c.calls++; return true }
func (c *checkPainter) line(cl *ColorLine)                                     { c.calls++; c.stops += len(cl.Stops(nil)) }
func (c *checkPainter) LinearGradient(cl *ColorLine, _, _, _, _, _, _ float32) { c.line(cl) }
func (c *checkPainter) RadialGradient(cl *ColorLine, _, _, _, _, _, _ float32) { c.line(cl) }
func (c *checkPainter) SweepGradient(cl *ColorLine, _, _, _, _ float32)        { c.line(cl) }
func (c *checkPainter) PushGroup(CompositeMode)                                { c.calls++; c.groups++ }
func (c *checkPainter) PopGroup(CompositeMode) {
	c.calls++
	if c.groups--; c.groups < 0 {
		c.t.Fatal("unbalanced PopGroup")
	}
}
func (c *checkPainter) done() {
	if c.transforms != 0 || c.clips != 0 || c.groups != 0 {
		c.t.Fatalf("unbalanced: %d transforms, %d clips, %d groups open", c.transforms, c.clips, c.groups)
	}
}

// colrV1 assembles a COLR version 1 table from base glyph paints and a
// layer list. Paint offsets inside each paint are relative to the paint,
// so paints are given as self-contained byte strings.
func colrV1(base map[uint16][]byte, layers [][]byte) []byte {
	out := make([]byte, 34)
	binary.BigEndian.PutUint16(out[0:], 1)
	// BaseGlyphList
	binary.BigEndian.PutUint32(out[14:], uint32(len(out)))
	var gids []uint16
	for g := range base {
		gids = append(gids, g)
	}
	for i := range gids { // sort
		for j := i + 1; j < len(gids); j++ {
			if gids[j] < gids[i] {
				gids[i], gids[j] = gids[j], gids[i]
			}
		}
	}
	bl := make([]byte, 4+6*len(gids))
	binary.BigEndian.PutUint32(bl, uint32(len(gids)))
	for i, g := range gids {
		binary.BigEndian.PutUint16(bl[4+6*i:], g)
		binary.BigEndian.PutUint32(bl[4+6*i+2:], uint32(len(bl)))
		bl = append(bl, base[g]...)
	}
	out = append(out, bl...)
	// LayerList
	binary.BigEndian.PutUint32(out[18:], uint32(len(out)))
	ll := make([]byte, 4+4*len(layers))
	binary.BigEndian.PutUint32(ll, uint32(len(layers)))
	for i, p := range layers {
		binary.BigEndian.PutUint32(ll[4+4*i:], uint32(len(ll)))
		ll = append(ll, p...)
	}
	return append(out, ll...)
}

func colrLayers(n uint8, first uint32) []byte {
	return []byte{1, n, byte(first >> 24), byte(first >> 16), byte(first >> 8), byte(first)}
}

func colrGlyph(g uint16) []byte { return []byte{11, byte(g >> 8), byte(g)} }

// glyphSolid is PaintGlyph(g) over PaintSolid(index 0).
func glyphSolid(g uint16) []byte {
	return []byte{10, 0, 0, 6, byte(g >> 8), byte(g), 2, 0, 0, 0x40, 0}
}

func paintAll(t *testing.T, f *Font, n int) *checkPainter {
	c := &checkPainter{t: t}
	start := time.Now()
	for g := 0; g < n; g++ {
		f.Paint(sfnt.GlyphID(g), c, nil)
		c.done()
		f.Extents(sfnt.GlyphID(g), nil)
	}
	// Only a hang guard: the work bounds are asserted on the painter's
	// call counts, which do not depend on machine speed (-race on a busy
	// machine took TestLayerBomb past the 2 s this used to allow; it takes
	// 0.1 s without -race).
	if d := time.Since(start); d > 60*time.Second {
		t.Errorf("took %v", d)
	}
	return c
}

// TestLayerBomb: each layer paints all 255 layers of the next level, 64
// levels deep. HarfBuzz's edge limit keeps the walk short.
func TestLayerBomb(t *testing.T) {
	var layers [][]byte
	const levels = 64
	for l := 0; l < levels; l++ {
		for i := 0; i < 255; i++ {
			if l == levels-1 {
				layers = append(layers, glyphSolid(1))
			} else {
				layers = append(layers, colrLayers(255, uint32(255*(l+1))))
			}
		}
	}
	f := buildFont(t, 4, map[string][]byte{"COLR": colrV1(map[uint16][]byte{1: colrLayers(255, 0)}, layers)})
	c := paintAll(t, f, 4)
	if c.calls > 4*maxGraphEdgeCount*4 {
		t.Errorf("%d calls", c.calls)
	}
}

// TestColrGlyphCycle: glyphs that paint each other in a cycle stop.
func TestColrGlyphCycle(t *testing.T) {
	f := buildFont(t, 4, map[string][]byte{"COLR": colrV1(map[uint16][]byte{
		1: colrGlyph(2), 2: colrLayers(2, 0), 3: colrGlyph(3),
	}, [][]byte{glyphSolid(1), colrGlyph(1)})})
	paintAll(t, f, 4)
}

// TestLongColorLine: shared colour lines of 65535 stops are charged to
// the budget, so painting stops after a bounded number of stops.
func TestLongColorLine(t *testing.T) {
	line := make([]byte, 3+6*65535)
	binary.BigEndian.PutUint16(line[1:], 65535)
	grad := append([]byte{6, 0, 0, 16, 0, 0, 0, 0, 0, 10, 0, 0, 0, 0, 0, 20}, line...)
	var layers [][]byte
	// 255 layers that all point at one gradient: PaintGlyph(1, gradient).
	pg := append([]byte{10, 0, 0, 6, 0, 1}, grad...)
	for i := 0; i < 255; i++ {
		layers = append(layers, pg)
	}
	f := buildFont(t, 2, map[string][]byte{"COLR": colrV1(map[uint16][]byte{1: colrLayers(255, 0)}, layers)})
	c := paintAll(t, f, 2)
	if c.stops > budgetGlyph/16*3 {
		t.Errorf("%d stops", c.stops)
	}
}

// FuzzPaint paints every glyph of fonts with corrupted COLR, CPAL, CBDT
// and sbix tables and checks that calls stay balanced.
func FuzzPaint(f *testing.F) {
	b, err := os.ReadFile("testdata/colr.ttf")
	if err != nil {
		f.Fatal(err)
	}
	sf, err := sfnt.Parse(b)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(sf.Table("COLR"), sf.Table("CPAL"), []byte(nil), []byte(nil))
	b2, _ := os.ReadFile("testdata/bitmap.ttf")
	if sf2, err := sfnt.Parse(b2); err == nil {
		f.Add([]byte(nil), []byte(nil), []byte(nil), sf2.Table("sbix"))
	}
	f.Fuzz(func(t *testing.T, colr, cpal, cbdt, sbix []byte) {
		tables := map[string][]byte{}
		for k, v := range map[string][]byte{"COLR": colr, "CPAL": cpal, "CBDT": cbdt, "CBLC": cbdt, "sbix": sbix} {
			if len(v) > 0 {
				tables[k] = v
			}
		}
		font := buildFont(t, 40, tables)
		for g := 0; g < 40; g++ {
			c := &checkPainter{t: t}
			font.Paint(sfnt.GlyphID(g), c, &PaintOptions{Palette: g % 3, Slant: 0.2})
			c.done()
			font.Extents(sfnt.GlyphID(g), nil)
			font.PNG(sfnt.GlyphID(g), g)
			font.Layers(sfnt.GlyphID(g))
		}
		font.Palette(0)
	})
}
