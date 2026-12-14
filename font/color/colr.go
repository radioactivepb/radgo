package color

import (
	"math"

	"git.radon.win/radon/radlib-go/v2/font/internal/varstore"
	"git.radon.win/radon/radlib-go/v2/font/sfnt"
)

// noVar is the VarIndexBase of a value that does not vary
// (NO_VARIATION_INDEX).
const noVar = 0xFFFFFFFF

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
	// Variations (version 1): the DeltaSetIndexMap (nil: indices are
	// used as they are), the item variation store, and the store at the
	// font's instance (nil at the default instance, where nothing
	// varies).
	varMap *varstore.DeltaSetMap
	store  *varstore.Store
	vars   *varstore.Instance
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
		t.varMap = varstore.ParseDeltaSetMap(d.from(d.u32(26)))
		// A store that does not parse has no deltas, as HarfBuzz's sanitizer
		// neuters it.
		t.store, _ = varstore.Parse(d.from(d.u32(30)))
	}
	return t
}

// setCoords sets the instance's normalized coordinates (F2Dot14, one per
// axis); nil or all zero is the default instance.
func (t *colrTable) setCoords(coords []int16) {
	t.vars = nil
	for _, c := range coords {
		if c != 0 {
			t.vars = varstore.NewInstance(t.store, coords)
			return
		}
	}
}

// delta returns the delta of value i of a variable record whose
// VarIndexBase is base, at the font's instance: HarfBuzz's
// ItemVarStoreInstancer (base+i, through the DeltaSetIndexMap if there is
// one). It is 0 at the default instance and for noVar.
func (t *colrTable) delta(base uint32, i int) float32 {
	if t.vars == nil || base == noVar {
		return 0
	}
	idx := base + uint32(i) // wraps like HarfBuzz's unsigned sum
	var outer, inner int
	if t.varMap != nil {
		// Clamped so int(idx) stays non-negative on 386; Lookup clamps
		// to the map's last entry anyway.
		outer, inner = t.varMap.Lookup(int(min(idx, math.MaxInt32)))
	} else {
		outer, inner = int(idx>>16), int(idx&0xFFFF)
	}
	return t.vars.Delta(outer, inner)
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
			f := b.u8(0)
			if (f != 1 && f != 2) || len(b) < 9 || (f == 2 && len(b) < 13) {
				return Extents{}, false
			}
			xMin, yMin, xMax, yMax := int32(b.i16(1)), int32(b.i16(3)), int32(b.i16(5)), int32(b.i16(7))
			if f == 2 && t.vars != nil {
				// A variable box grows outward to whole units.
				base := b.u32(9)
				xMin = satAdd32(xMin, floorInt32(t.delta(base, 0)))
				yMin = satAdd32(yMin, floorInt32(t.delta(base, 1)))
				xMax = satAdd32(xMax, ceilInt32(t.delta(base, 2)))
				yMax = satAdd32(yMax, ceilInt32(t.delta(base, 3)))
			}
			return Extents{XBearing: xMin, YBearing: yMax, Width: satSub32(xMax, xMin), Height: satSub32(yMin, yMax)}, true
		}
	}
	return Extents{}, false
}

func clamp32(v float64) int32 { return int32(min(max(v, math.MinInt32), math.MaxInt32)) }

func satAdd32(a, b int32) int32 { return clamp32(float64(int64(a) + int64(b))) }
func satSub32(a, b int32) int32 { return clamp32(float64(int64(a) - int64(b))) }

func floorInt32(x float32) int32 { return clamp32(math.Floor(float64(x))) }
func ceilInt32(x float32) int32  { return clamp32(math.Ceil(float64(x))) }

// Values of variable records, with their deltas, computed in float32 as
// HarfBuzz does: fword is an FWORD, ufword a UFWORD, f2dot14 and fixed
// the fixed-point types (to_float with an offset).
func (c *paintCtx) fword(p data, off int, base uint32, i int) float32 {
	return float32(p.i16(off)) + c.f.colr.delta(base, i)
}

func (c *paintCtx) ufword(p data, off int, base uint32, i int) float32 {
	return float32(p.u16(off)) + c.f.colr.delta(base, i)
}

func (c *paintCtx) f2dot14(p data, off int, base uint32, i int) float32 {
	return (float32(p.i16(off)) + c.f.colr.delta(base, i)) / (1 << 14)
}

func (c *paintCtx) fixed(p data, off int, base uint32, i int) float32 {
	return (float32(int32(p.u32(off))) + c.f.colr.delta(base, i)) / (1 << 16)
}

// varBase returns a Paint's VarIndexBase, its last field in the variable
// formats (odd formats 3 to 31 but 13, whose index is in its
// VarAffine2x3), or noVar.
func varBase(p data, format int) uint32 {
	if format < 3 || format > 31 || format%2 == 0 || format == 13 {
		return noVar
	}
	return p.u32(paintSizes[format] - 4)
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
	v := varBase(p, format)
	switch format {
	case 1: // PaintColrLayers
		c.paintColrLayers(p)
	case 2, 3: // PaintSolid
		col, fg := c.color(p.u16(1), c.f2dot14(p, 3, v, 0))
		pt.Color(col, fg)
	case 4, 5: // PaintLinearGradient
		cl := c.colorLine(child(p, 1), format == 5)
		x0, y0 := c.fword(p, 4, v, 0), c.fword(p, 6, v, 1)
		x1, y1 := c.fword(p, 8, v, 2), c.fword(p, 10, v, 3)
		x2, y2 := c.fword(p, 12, v, 4), c.fword(p, 14, v, 5)
		// A gradient whose P1 or P2 is at its P0 is ill-formed.
		if (x1 == x0 && y1 == y0) || (x2 == x0 && y2 == y0) {
			return
		}
		pt.LinearGradient(cl, x0, y0, x1, y1, x2, y2)
	case 6, 7: // PaintRadialGradient
		cl := c.colorLine(child(p, 1), format == 7)
		pt.RadialGradient(cl, c.fword(p, 4, v, 0), c.fword(p, 6, v, 1), c.ufword(p, 8, v, 2),
			c.fword(p, 10, v, 3), c.fword(p, 12, v, 4), c.ufword(p, 14, v, 5))
	case 8, 9: // PaintSweepGradient
		cl := c.colorLine(child(p, 1), format == 9)
		pt.SweepGradient(cl, c.fword(p, 4, v, 0), c.fword(p, 6, v, 1),
			(c.f2dot14(p, 8, v, 2)+1)*math.Pi, (c.f2dot14(p, 10, v, 3)+1)*math.Pi)
	case 10: // PaintGlyph
		c.paintGlyph(child(p, 1), sfnt.GlyphID(p.u16(4)))
	case 11: // PaintColrGlyph
		c.paintColrGlyph(uint32(p.u16(1)))
	case 12, 13: // PaintTransform
		a := child(p, 4)
		if len(a) < 24 || (format == 13 && len(a) < 28) {
			a = nil // a null transform is all zeros
		}
		if format == 13 && a != nil {
			v = a.u32(24)
		}
		pushTransform(pt, c.fixed(a, 0, v, 0), c.fixed(a, 4, v, 1), c.fixed(a, 8, v, 2),
			c.fixed(a, 12, v, 3), c.fixed(a, 16, v, 4), c.fixed(a, 20, v, 5))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 14, 15: // PaintTranslate
		pushTranslate(pt, c.fword(p, 4, v, 0), c.fword(p, 6, v, 1))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 16, 17: // PaintScale
		pushTransform(pt, c.f2dot14(p, 4, v, 0), 0, 0, c.f2dot14(p, 6, v, 1), 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 18, 19: // PaintScaleAroundCenter
		pushScaleAroundCenter(pt, c.f2dot14(p, 4, v, 0), c.f2dot14(p, 6, v, 1), c.fword(p, 8, v, 2), c.fword(p, 10, v, 3))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 20, 21: // PaintScaleUniform
		s := c.f2dot14(p, 4, v, 0)
		pushTransform(pt, s, 0, 0, s, 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 22, 23: // PaintScaleUniformAroundCenter
		s := c.f2dot14(p, 4, v, 0)
		pushScaleAroundCenter(pt, s, s, c.fword(p, 6, v, 1), c.fword(p, 8, v, 2))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 24, 25: // PaintRotate
		sn, cs := sincos(c.f2dot14(p, 4, v, 0) * math.Pi)
		pushTransform(pt, cs, sn, -sn, cs, 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 26, 27: // PaintRotateAroundCenter
		pushRotateAroundCenter(pt, c.f2dot14(p, 4, v, 0), c.fword(p, 6, v, 1), c.fword(p, 8, v, 2))
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 28, 29: // PaintSkew
		pushSkewAroundCenter(pt, c.f2dot14(p, 4, v, 0), c.f2dot14(p, 6, v, 1), 0, 0)
		c.recurse(child(p, 1))
		pt.PopTransform()
	case 30, 31: // PaintSkewAroundCenter
		pushSkewAroundCenter(pt, c.f2dot14(p, 4, v, 0), c.f2dot14(p, 6, v, 1), c.fword(p, 8, v, 2), c.fword(p, 10, v, 3))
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
		col, fg := c.color(paint.u16(1), c.f2dot14(paint, 3, varBase(paint, int(paint[0])), 0))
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
