// Package colrtest builds colour fonts with hostile or special COLR
// tables for tests: a small base font (radlib's font/color/testdata,
// "colr.ttf") with its COLR table swapped, and for the outline tests its
// glyf table too.
package colrtest

import (
	_ "embed"
	"encoding/binary"
	"sort"
	"testing"
)

//go:embed colr.ttf
var base []byte

// Base returns a copy of the base font, colr.ttf.
func Base(tb testing.TB) []byte {
	tb.Helper()
	return append([]byte(nil), base...)
}

// SwapTable returns the sfnt font b with table tag replaced by data.
func SwapTable(tb testing.TB, b []byte, tag string, data []byte) []byte {
	tb.Helper()
	if len(b) < 12 {
		tb.Fatal("SwapTable: short font")
	}
	n := int(binary.BigEndian.Uint16(b[4:]))
	if len(b) < 12+16*n {
		tb.Fatal("SwapTable: short table directory")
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
			tb.Fatalf("SwapTable: table %q out of range", t)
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

// V1 builds a COLR version 1 table from base glyph paints and a
// layer list; offsets inside each paint are relative to the paint, as
// in radlib-go font/color's hostile tests.
func V1(base map[uint16][]byte, layers [][]byte) []byte {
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

// V1Clip is V1 with a clip box, in font units, for the base
// glyphs in clips.
func V1Clip(base map[uint16][]byte, layers [][]byte, clips map[uint16][4]int16) []byte {
	out := V1(base, layers)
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

// Solid is PaintSolid(palette index 0), which fills the clip.
func Solid() []byte { return []byte{2, 0, 0, 0x40, 0} }

// Glyph is PaintGlyph(g) over paint.
func Glyph(g uint16, paint []byte) []byte {
	return append([]byte{10, 0, 0, 6, byte(g >> 8), byte(g)}, paint...)
}

// GlyphSolid is PaintGlyph(g) over PaintSolid(palette index 0).
func GlyphSolid(g uint16) []byte { return Glyph(g, Solid()) }

// Scale is PaintScale(paint) by sx and sy, in 1/16384ths.
func Scale(sx, sy int16, paint []byte) []byte {
	out := []byte{16, 0, 0, 8, byte(uint16(sx) >> 8), byte(sx), byte(uint16(sy) >> 8), byte(sy)}
	return append(out, paint...)
}

// Sweep is PaintSweepGradient around the middle of the em with n stops.
func Sweep(n int) []byte {
	out := []byte{8, 0, 0, 12, 1, 0xF4, 1, 0xF4, 0, 0, 0x40, 0} // centre (500, 500), half a turn
	out = append(out, 1, byte(n>>8), byte(n))                   // ColorLine: repeat, n stops
	for i := range n {
		o := i * 16384 / n
		out = append(out, byte(o>>8), byte(o), 0, byte(i&1), 0x40, 0)
	}
	return out
}

// Linear is PaintLinearGradient across the em with n stops, out of
// order.
func Linear(n int) []byte {
	out := []byte{4, 0, 0, 16, 0, 0, 0, 0, 3, 0xE8, 0, 0, 0, 0, 3, 0xE8} // (0, 0) to (1000, 0), (0, 1000)
	out = append(out, 0, byte(n>>8), byte(n))                            // ColorLine: pad, n stops
	for i := range n {
		o := (i * 7919 % n) * 16384 / n
		out = append(out, byte(o>>8), byte(o), 0, byte(i&1), 0x40, 0)
	}
	return out
}

// Composite is PaintComposite(source, SrcOver, backdrop).
func Composite(src, backdrop []byte) []byte { return CompositeMode(src, backdrop, 3) }

// CompositeMode is PaintComposite(source, mode, backdrop); mode 24 is
// the hue blend.
func CompositeMode(src, backdrop []byte, mode byte) []byte {
	out := []byte{32, 0, 0, byte(8 + len(src)), mode, 0, 0, 8}
	return append(append(out, src...), backdrop...)
}

// NestComposite is depth PaintComposites nested in their backdrops.
func NestComposite(g uint16, depth int) []byte {
	a := GlyphSolid(g)
	if depth == 0 {
		return a
	}
	// The offsets are 24-bit; the nest stays well under that.
	out := []byte{32, 0, 0, byte(8 + len(a)), 3, 0, 0, 8}
	return append(append(out, a...), NestComposite(g, depth-1)...)
}

// Layers is PaintColrLayers(n layers from first).
func Layers(n uint8, first uint32) []byte {
	return []byte{1, n, byte(first >> 24), byte(first >> 16), byte(first >> 8), byte(first)}
}

// Nest is base glyph 1 as depth nested PaintComposites.
func Nest(depth int) []byte {
	return V1(map[uint16][]byte{1: NestComposite(1, depth)}, nil)
}

// Grid returns a paint that is paint outer x inner times over (inner at
// most 255), and the layer list it needs: with 64 x 255 it is 16320
// paints, the most radlib's walk allows.
func Grid(outer, inner int, paint []byte) (root []byte, layers [][]byte) {
	for range outer {
		layers = append(layers, Layers(uint8(inner), uint32(outer)))
	}
	for range inner {
		layers = append(layers, paint)
	}
	return Layers(uint8(outer), 0), layers
}

// GridFont is base glyph 1 as outer x inner times paint.
func GridFont(outer, inner int, paint []byte) []byte {
	root, layers := Grid(outer, inner, paint)
	return V1(map[uint16][]byte{1: root}, layers)
}

// EmClip is a clip box of the whole em for glyph 1. With it radlib
// takes the glyph's bounds from the box; without, it walks the paint
// for them, and that walk is the slow part of a test of many layers of
// a big outline.
var EmClip = map[uint16][4]int16{1: {0, 0, 1000, 1000}}

// ManyComposites is base glyph 1 as 16320 PaintComposites.
func ManyComposites() []byte {
	return GridFont(64, 255, Composite(GlyphSolid(1), GlyphSolid(1)))
}

// Thin is the review's glyph: glyph 1 squeezed to a thousandth
// of its width and stretched to twice its height, as a clip that outer
// x inner paints fill. At 1300 px it is about 1.3 by 2070 pixels.
func Thin(outer, inner int, paint []byte) []byte {
	root, layers := Grid(outer, inner, paint)
	return V1(map[uint16][]byte{1: Scale(16, 0x7F5C, Glyph(1, root))}, layers)
}

// Font is colr.ttf with COLR table colr.
func Font(tb testing.TB, colr []byte) []byte {
	tb.Helper()
	return SwapTable(tb, Base(tb), "COLR", colr)
}

// Zigzag is colr.ttf with COLR table colr and the outlines of
// glyphs first to last (from 1) replaced by a zigzag of n points each
// across the em, as lines or, with curve set, as n/2 curves. The loca
// table becomes the long format, which is what lets a glyph have 65535
// points.
func Zigzag(tb testing.TB, colr []byte, last, n int, curve bool) []byte {
	tb.Helper()
	b := Base(tb)
	glyf, loca, head := Table(tb, b, "glyf"), Table(tb, b, "loca"), Table(tb, b, "head")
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
		tb.Fatalf("Zigzag: the font has %d glyphs", len(offs)-1)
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
	b = SwapTable(tb, b, "COLR", colr)
	b = SwapTable(tb, b, "glyf", ng)
	b = SwapTable(tb, b, "loca", nl)
	return SwapTable(tb, b, "head", nh)
}

// Table returns table tag of the sfnt font b.
func Table(tb testing.TB, b []byte, tag string) []byte {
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
