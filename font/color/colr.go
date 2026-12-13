package color

import (
	"math"

	"git.radon.win/radon/radlib-go/v2/font/sfnt"
)

// colrTable is the COLR table.
type colrTable struct {
	d          data
	version    uint16
	numBase    int
	baseGlyphs data // BaseGlyphRecords, 6 bytes each
	layerRecs  data // LayerRecords, 4 bytes each
	// Version 1.
	baseList  data // BaseGlyphList
	layerList data // LayerList
	clipList  data // ClipList
}

func parseCOLR(b []byte) colrTable {
	d := data(b)
	if len(d) < 14 {
		return colrTable{}
	}
	t := colrTable{d: d, version: d.u16(0), numBase: int(d.u16(2))}
	// HarfBuzz's sanitizer rejects the table if the version 0 arrays do
	// not fit.
	base, layers, numLayers := d.u32(4), d.u32(8), int(d.u16(12))
	if uint64(base)+6*uint64(t.numBase) > uint64(len(d)) || uint64(layers)+4*uint64(numLayers) > uint64(len(d)) {
		return colrTable{}
	}
	t.baseGlyphs = d[base : int(base)+6*t.numBase]
	t.layerRecs = d[layers : int(layers)+4*numLayers]
	if t.version >= 1 {
		if len(d) < 34 {
			return colrTable{}
		}
		// Subtables that do not fit are dropped, as the sanitizer
		// neuters their offsets.
		if l := d.from(d.u32(14)); len(l) >= 4 && uint64(4)+6*uint64(l.u32(0)) <= uint64(len(l)) {
			t.baseList = l
		}
		if l := d.from(d.u32(18)); len(l) >= 4 && uint64(4)+4*uint64(l.u32(0)) <= uint64(len(l)) {
			t.layerList = l
		}
		if l := d.from(d.u32(22)); len(l) >= 5 && uint64(5)+7*uint64(l.u32(1)) <= uint64(len(l)) {
			t.clipList = l
		}
	}
	return t
}

func (t *colrTable) hasData() bool { return t.d != nil && (t.numBase > 0 || t.version > 0) }

// baseGlyphRecord finds g's version 0 record.
func (t *colrTable) baseGlyphRecord(g uint32) (data, bool) {
	lo, hi := 0, t.numBase
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		v := uint32(t.baseGlyphs.u16(6 * m))
		switch {
		case g < v:
			hi = m
		case g > v:
			lo = m + 1
		default:
			return t.baseGlyphs[6*m : 6*m+6], true
		}
	}
	return nil, false
}

// layers returns a version 0 record's LayerRecords, clipped to those
// that exist.
func (t *colrTable) layers(rec data) data {
	first, n := int(rec.u16(2)), int(rec.u16(4))
	all := len(t.layerRecs) / 4
	if first > all {
		return nil
	}
	end := min(first+n, all)
	return t.layerRecs[4*first : 4*end]
}

// basePaint returns g's version 1 root paint, or nil.
func (t *colrTable) basePaint(g uint32) data {
	l := t.baseList
	if l == nil {
		return nil
	}
	lo, hi := 0, int(l.u32(0))
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		r := 4 + 6*m
		v := uint32(l.u16(r))
		switch {
		case g < v:
			hi = m
		case g > v:
			lo = m + 1
		default:
			p := l.from(l.u32(r + 2))
			if p == nil {
				return data{} // a null paint: present but paints nothing
			}
			return p
		}
	}
	return nil
}

// layerPaint returns paint i of the LayerList.
func (t *colrTable) layerPaint(i uint32) data {
	if t.layerList == nil || i >= t.layerList.u32(0) {
		return nil
	}
	return t.layerList.from(t.layerList.u32(4 + 4*int(i)))
}

// clipBox returns g's ClipBox as extents.
func (t *colrTable) clipBox(g uint32) (Extents, bool) {
	l := t.clipList
	if l == nil {
		return Extents{}, false
	}
	lo, hi := 0, int(l.u32(1))
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		r := 5 + 7*m
		switch {
		case g < uint32(l.u16(r)):
			hi = m
		case g > uint32(l.u16(r+2)):
			lo = m + 1
		default:
			b := l.from(l.u24(r + 4))
			if f := b.u8(0); (f != 1 && f != 2) || len(b) < 9 || (f == 2 && len(b) < 13) {
				return Extents{}, false
			}
			xMin, yMin, xMax, yMax := int32(b.i16(1)), int32(b.i16(3)), int32(b.i16(5)), int32(b.i16(7))
			return Extents{XBearing: xMin, YBearing: yMax, Width: xMax - xMin, Height: yMin - yMax}, true
		}
	}
	return Extents{}, false
}

// paintSizes are the fixed sizes of Paint formats 1 to 32. A paint that
// does not fit is treated as null, as HarfBuzz's sanitizer neuters it.
var paintSizes = [33]int{0, 6, 5, 9, 16, 20, 16, 20, 12, 16, 6, 3, 7, 7, 8, 12, 8, 12, 12, 16,
	6, 10, 10, 14, 6, 10, 10, 14, 8, 12, 12, 16, 8}

// child follows an Offset24 to a sub-paint at pos.
func child(p data, pos int) data { return p.from(p.u24(pos)) }

// dispatch paints one Paint table (Paint::dispatch and the paint_glyph
// methods of every format).
func (c *paintCtx) dispatch(p data) {
	format := int(p.u8(0))
	if format == 0 || format >= len(paintSizes) || len(p) < paintSizes[format] {
		return
	}
	pt := c.p
	switch format {
	case 1: // PaintColrLayers
		c.paintColrLayers(p)
	case 2, 3: // PaintSolid
		col, fg := c.color(p.u16(1), p.f2dot14(3))
		pt.Color(col, fg)
	case 4, 5: // PaintLinearGradient
		cl := c.colorLine(child(p, 1), format == 5)
		x0, y0 := float32(p.i16(4)), float32(p.i16(6))
		x1, y1 := float32(p.i16(8)), float32(p.i16(10))
		x2, y2 := float32(p.i16(12)), float32(p.i16(14))
		// A gradient whose P1 or P2 is at its P0 is ill-formed.
		if (x1 == x0 && y1 == y0) || (x2 == x0 && y2 == y0) {
			return
		}
		pt.LinearGradient(cl, x0, y0, x1, y1, x2, y2)
	case 6, 7: // PaintRadialGradient
		cl := c.colorLine(child(p, 1), format == 7)
		pt.RadialGradient(cl, float32(p.i16(4)), float32(p.i16(6)), float32(p.u16(8)),
			float32(p.i16(10)), float32(p.i16(12)), float32(p.u16(14)))
	case 8, 9: // PaintSweepGradient
		cl := c.colorLine(child(p, 1), format == 9)
		pt.SweepGradient(cl, float32(p.i16(4)), float32(p.i16(6)),
			(p.f2dot14(8)+1)*math.Pi, (p.f2dot14(10)+1)*math.Pi)
	case 10: // PaintGlyph
		c.paintGlyph(child(p, 1), sfnt.GlyphID(p.u16(4)))
	case 11: // PaintColrGlyph
		c.paintColrGlyph(uint32(p.u16(1)))
	case 12, 13: // PaintTransform
		a := child(p, 4)
		if len(a) < 24 || (format == 13 && len(a) < 28) {
			a = nil // a null transform is all zeros
		}
		pushTransform(pt, a.fixed(0), a.fixed(4), a.fixed(8), a.fixed(12), a.fixed(16), a.fixed(20))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 14, 15: // PaintTranslate
		pushTranslate(pt, float32(p.i16(4)), float32(p.i16(6)))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 16, 17: // PaintScale
		pushTransform(pt, p.f2dot14(4), 0, 0, p.f2dot14(6), 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 18, 19: // PaintScaleAroundCenter
		pushScaleAroundCenter(pt, p.f2dot14(4), p.f2dot14(6), float32(p.i16(8)), float32(p.i16(10)))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 20, 21: // PaintScaleUniform
		s := p.f2dot14(4)
		pushTransform(pt, s, 0, 0, s, 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 22, 23: // PaintScaleUniformAroundCenter
		s := p.f2dot14(4)
		pushScaleAroundCenter(pt, s, s, float32(p.i16(6)), float32(p.i16(8)))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 24, 25: // PaintRotate
		sn, cs := sincos(p.f2dot14(4) * math.Pi)
		pushTransform(pt, cs, sn, -sn, cs, 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 26, 27: // PaintRotateAroundCenter
		pushRotateAroundCenter(pt, p.f2dot14(4), float32(p.i16(6)), float32(p.i16(8)))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 28, 29: // PaintSkew
		pushSkewAroundCenter(pt, p.f2dot14(4), p.f2dot14(6), 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 30, 31: // PaintSkewAroundCenter
		pushSkewAroundCenter(pt, p.f2dot14(4), p.f2dot14(6), float32(p.i16(8)), float32(p.i16(10)))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 32: // PaintComposite
		mode := CompositeMode(p.u8(4))
		if mode > CompositeHSLLuminosity {
			mode = CompositeClear
		}
		pt.PushGroup(CompositeSrcOver)
		c.recurse(child(p, 5))
		pt.PushGroup(mode)
		c.recurse(child(p, 1))
		pt.PopGroup(mode)
		pt.PopGroup(CompositeSrcOver)
	}
}

// pushTransform drops negative zero from the translation, as HarfBuzz.
func pushTransform(p Painter, xx, yx, xy, yy, dx, dy float32) {
	if dx == 0 {
		dx = 0
	}
	if dy == 0 {
		dy = 0
	}
	p.PushTransform(xx, yx, xy, yy, dx, dy)
}

func (c *paintCtx) colorLine(d data, variable bool) *ColorLine {
	stride := 6
	if variable {
		stride = 10
	}
	n := int(d.u16(1))
	if 3+stride*n > len(d) {
		n = 0 // the sanitizer neuters a colour line that does not fit
	}
	ext := Extend(d.u8(0))
	if ext > ExtendReflect {
		ext = ExtendPad
	}
	return &ColorLine{c: c, d: d, extend: ext, n: n, stride: stride}
}

// paintGlyph is PaintGlyph::paint_glyph.
func (c *paintCtx) paintGlyph(paint data, g sfnt.GlyphID) {
	pt := c.p
	// A glyph filled with a solid colour is one FillGlyph.
	if c.depthLeft > 0 && c.edgeCount > 0 && len(paint) >= 5 && (paint[0] == 2 || (paint[0] == 3 && len(paint) >= 9)) {
		c.edgeCount--
		col, fg := c.color(paint.u16(1), paint.f2dot14(3))
		pt.PushTransform(1, 0, 0, 1, 0, 0) // inverse font transform
		pt.FillGlyph(g, col, fg)
		pt.PopTransform()
		return
	}
	pt.PushTransform(1, 0, 0, 1, 0, 0)
	pt.PushClipGlyph(g)
	pt.PushTransform(1, 0, 0, 1, 0, 0)
	c.recurse(paint)
	pt.PopTransform()
	pt.PopClip()
	pt.PopTransform()
}

// paintColrLayers is PaintColrLayers::paint_glyph.
func (c *paintCtx) paintColrLayers(p data) {
	n, first := uint32(p.u8(1)), p.u32(2)
	node := c.layers.enter()
	defer c.layers.leave()
	for i := first; i < first+n; i++ { // wraps like HarfBuzz's unsigned sum
		if !c.layers.visit(node, i) {
			return
		}
		c.recurse(c.f.colr.layerPaint(i))
	}
}

// paintColrGlyph is PaintColrGlyph::paint_glyph.
func (c *paintCtx) paintColrGlyph(g uint32) {
	node := c.glyphs.enter()
	defer c.glyphs.leave()
	if !c.glyphs.visit(node, g) {
		return
	}
	pt := c.p
	pt.PushTransform(1, 0, 0, 1, 0, 0)
	if pt.ColorGlyph(sfnt.GlyphID(g)) {
		pt.PopTransform()
		return
	}
	pt.PopTransform()
	t := &c.f.colr
	paint := t.basePaint(g)
	ext, hasClip := t.clipBox(g)
	if hasClip {
		pt.PushClipRect(float32(ext.XBearing), float32(ext.YBearing+ext.Height),
			float32(ext.XBearing+ext.Width), float32(ext.YBearing))
	}
	if paint != nil {
		c.recurse(paint)
	}
	if hasClip {
		pt.PopClip()
	}
}
