package color

import (
	stdcolor "image/color"
	"math"

	"git.radon.win/radon/radlib-go/font/sfnt"
)

// Extents returns the bounds of colour glyph g in font units, as
// HarfBuzz's hb_font_get_glyph_extents does for colour glyphs: from the
// sbix or CBDT bitmap, or for COLR glyphs from the clip box or else the
// painted area. It returns false for glyphs without colour data; use the
// outline's bounds for those.
func (f *Font) Extents(g sfnt.GlyphID, opt *PaintOptions) (Extents, bool) {
	if opt == nil {
		opt = &PaintOptions{}
	}
	if e, ok := f.bitmapExtents(uint32(g), opt.PPEM); ok {
		return e, true
	}
	if !f.colr.hasData() {
		return Extents{}, false
	}
	if e, ok := f.colr.clipBox(uint32(g)); ok {
		return e, true
	}
	var x extentsPainter
	x.init(f.sf)
	if !f.paintGlyphCtx(uint32(g), &x, &PaintOptions{}, true, &x.budget) {
		return Extents{}, false
	}
	return x.groups[len(x.groups)-1].ext.glyphExtents(), true
}

// boundedPainter is hb_paint_bounded: it finds whether a paint graph
// paints only inside clips, which COLR requires of glyphs without a clip
// box.
type boundedPainter struct {
	bounded bool
	clips   int
	groups  []bool
}

func (b *boundedPainter) PushTransform(_, _, _, _, _, _ float32) {}
func (b *boundedPainter) PopTransform()                          {}
func (b *boundedPainter) ColorGlyph(sfnt.GlyphID) bool           { return false }
func (b *boundedPainter) PushClipGlyph(sfnt.GlyphID)             { b.clips++ }
func (b *boundedPainter) PushClipRect(_, _, _, _ float32)        { b.clips++ }
func (b *boundedPainter) PopClip() {
	if b.clips > 0 {
		b.clips--
	}
}
func (b *boundedPainter) paint() {
	if b.clips == 0 {
		b.bounded = false
	}
}
func (b *boundedPainter) Color(stdcolor.NRGBA, bool) { b.paint() }
func (b *boundedPainter) FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, fg bool) {
	b.PushClipGlyph(g)
	b.Color(c, fg)
	b.PopClip()
}
func (b *boundedPainter) Image(Image) bool {
	b.clips++
	b.paint()
	b.PopClip()
	return true
}
func (b *boundedPainter) LinearGradient(*ColorLine, float32, float32, float32, float32, float32, float32) {
	b.paint()
}
func (b *boundedPainter) RadialGradient(*ColorLine, float32, float32, float32, float32, float32, float32) {
	b.paint()
}
func (b *boundedPainter) SweepGradient(*ColorLine, float32, float32, float32, float32) { b.paint() }
func (b *boundedPainter) PushGroup(CompositeMode) {
	b.groups = append(b.groups, b.bounded)
	b.bounded = true
}
func (b *boundedPainter) PopGroup(mode CompositeMode) {
	src := b.bounded
	if len(b.groups) > 0 {
		b.bounded = b.groups[len(b.groups)-1]
		b.groups = b.groups[:len(b.groups)-1]
	} else {
		b.bounded = false
	}
	switch mode {
	case CompositeClear:
		b.bounded = true
	case CompositeSrc, CompositeSrcOut:
		b.bounded = src
	case CompositeDest, CompositeDestOut:
	case CompositeSrcIn, CompositeDestIn:
		b.bounded = b.bounded && src
	default:
		b.bounded = b.bounded || src
	}
}

// extents is hb_extents_t: void when xmin > xmax.
type extents struct{ xmin, ymin, xmax, ymax float32 }

var voidExtents = extents{0, 0, -1, -1}

func (e extents) isEmpty() bool { return e.xmin >= e.xmax || e.ymin >= e.ymax }
func (e extents) isVoid() bool  { return e.xmin > e.xmax }

func (e *extents) union(o extents) {
	if o.isEmpty() {
		return
	}
	if e.isEmpty() {
		*e = o
		return
	}
	e.xmin, e.ymin = min(e.xmin, o.xmin), min(e.ymin, o.ymin)
	e.xmax, e.ymax = max(e.xmax, o.xmax), max(e.ymax, o.ymax)
}

func (e *extents) intersect(o extents) {
	if o.isEmpty() || e.isEmpty() {
		*e = voidExtents
		return
	}
	e.xmin, e.ymin = max(e.xmin, o.xmin), max(e.ymin, o.ymin)
	e.xmax, e.ymax = min(e.xmax, o.xmax), min(e.ymax, o.ymax)
}

func (e *extents) addPoint(x, y float32) {
	if e.isVoid() {
		*e = extents{x, y, x, y}
		return
	}
	e.xmin, e.ymin = min(e.xmin, x), min(e.ymin, y)
	e.xmax, e.ymax = max(e.xmax, x), max(e.ymax, y)
}

func (e extents) glyphExtents() Extents {
	if e.isVoid() {
		return Extents{}
	}
	x0, y0 := math.Round(float64(e.xmin)), math.Round(float64(e.ymin))
	x1, y1 := math.Round(float64(e.xmax)), math.Round(float64(e.ymax))
	for _, v := range []float64{x0, y0, x1, y1} {
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return Extents{}
		}
	}
	return Extents{XBearing: clampPos(x0), YBearing: clampPos(y1), Width: clampPos(x1 - x0), Height: clampPos(y0 - y1)}
}

// bounds is hb_bounds_t.
type boundsStatus uint8

const (
	unbounded boundsStatus = iota
	boundedStatus
	emptyBounds
)

type bounds struct {
	status boundsStatus
	ext    extents
}

func boundsOf(e extents) bounds {
	if e.isEmpty() {
		return bounds{emptyBounds, e}
	}
	return bounds{boundedStatus, e}
}

func (b *bounds) union(o bounds) {
	switch o.status {
	case unbounded:
		b.status = unbounded
	case boundedStatus:
		switch b.status {
		case emptyBounds:
			*b = o
		case boundedStatus:
			b.ext.union(o.ext)
		}
	}
}

func (b *bounds) intersect(o bounds) {
	switch o.status {
	case emptyBounds:
		b.status = emptyBounds
	case boundedStatus:
		switch b.status {
		case unbounded:
			*b = o
		case boundedStatus:
			b.ext.intersect(o.ext)
			if b.ext.isEmpty() {
				b.status = emptyBounds
			}
		}
	}
}

// affine is hb_transform_t.
type affine struct{ xx, yx, xy, yy, x0, y0 float32 }

func (a affine) mul(b affine) affine {
	return affine{
		a.xx*b.xx + a.xy*b.yx,
		a.yx*b.xx + a.yy*b.yx,
		a.xx*b.xy + a.xy*b.yy,
		a.yx*b.xy + a.yy*b.yy,
		a.xx*b.x0 + a.xy*b.y0 + a.x0,
		a.yx*b.x0 + a.yy*b.y0 + a.y0,
	}
}

func (a affine) apply(x, y float32) (float32, float32) {
	return a.x0 + a.xx*x + a.xy*y, a.y0 + a.yx*x + a.yy*y
}

func (a affine) transformExtents(e extents) extents {
	if e.isVoid() {
		return e
	}
	out := voidExtents
	for _, p := range [4][2]float32{{e.xmin, e.ymin}, {e.xmin, e.ymax}, {e.xmax, e.ymin}, {e.xmax, e.ymax}} {
		out.addPoint(a.apply(p[0], p[1]))
	}
	return out
}

// extentsPainter is hb_paint_extents: it computes the area a paint graph
// covers.
type extentsPainter struct {
	sf         *sfnt.Font
	transforms []affine
	clips      []bounds
	groups     []bounds
	budget     int64
	outline    sfnt.Outline
}

func (x *extentsPainter) init(sf *sfnt.Font) {
	x.sf = sf
	x.transforms = []affine{{1, 0, 0, 1, 0, 0}}
	x.clips = []bounds{{status: unbounded}}
	x.groups = []bounds{{status: emptyBounds, ext: voidExtents}}
	x.budget = budgetGlyph
}

func (x *extentsPainter) budgetPtr() *int64 { return &x.budget }

func (x *extentsPainter) PushTransform(xx, yx, xy, yy, dx, dy float32) {
	t := x.transforms[len(x.transforms)-1].mul(affine{xx, yx, xy, yy, dx, dy})
	x.transforms = append(x.transforms, t)
}

func (x *extentsPainter) PopTransform() {
	if len(x.transforms) > 1 {
		x.transforms = x.transforms[:len(x.transforms)-1]
	}
}

func (x *extentsPainter) ColorGlyph(sfnt.GlyphID) bool { return false }

func (x *extentsPainter) pushClip(e extents) {
	e = x.transforms[len(x.transforms)-1].transformExtents(e)
	b := boundsOf(e)
	b.intersect(x.clips[len(x.clips)-1])
	x.clips = append(x.clips, b)
}

func (x *extentsPainter) PushClipGlyph(g sfnt.GlyphID) {
	e := voidExtents
	if x.budget >= 0 && x.sf != nil && x.sf.LoadGlyph(g, &x.outline) == nil {
		for _, s := range x.outline.Segments {
			x.budget--
			if x.budget < 0 {
				break
			}
			n := 1
			switch s.Op {
			case sfnt.QuadTo:
				n = 2
			case sfnt.CubicTo:
				n = 3
			}
			for _, p := range s.Args[:n] {
				e.addPoint(p.X, p.Y)
			}
		}
	}
	x.pushClip(e)
}

func (x *extentsPainter) PushClipRect(xmin, ymin, xmax, ymax float32) {
	x.pushClip(extents{xmin, ymin, xmax, ymax})
}

func (x *extentsPainter) PopClip() {
	if len(x.clips) > 1 {
		x.clips = x.clips[:len(x.clips)-1]
	}
}

func (x *extentsPainter) paint() {
	x.groups[len(x.groups)-1].union(x.clips[len(x.clips)-1])
}

func (x *extentsPainter) Color(stdcolor.NRGBA, bool) { x.paint() }

func (x *extentsPainter) FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, fg bool) {
	x.PushClipGlyph(g)
	x.paint()
	x.PopClip()
}

func (x *extentsPainter) Image(img Image) bool {
	e := img.Extents
	x.pushClip(extents{float32(e.XBearing), float32(e.YBearing + e.Height), float32(e.XBearing + e.Width), float32(e.YBearing)})
	x.paint()
	x.PopClip()
	return true
}

func (x *extentsPainter) LinearGradient(*ColorLine, float32, float32, float32, float32, float32, float32) {
	x.paint()
}
func (x *extentsPainter) RadialGradient(*ColorLine, float32, float32, float32, float32, float32, float32) {
	x.paint()
}
func (x *extentsPainter) SweepGradient(*ColorLine, float32, float32, float32, float32) { x.paint() }

func (x *extentsPainter) PushGroup(CompositeMode) {
	x.groups = append(x.groups, bounds{status: emptyBounds, ext: voidExtents})
}

func (x *extentsPainter) PopGroup(mode CompositeMode) {
	if len(x.groups) < 2 {
		return
	}
	src := x.groups[len(x.groups)-1]
	x.groups = x.groups[:len(x.groups)-1]
	back := &x.groups[len(x.groups)-1]
	switch mode {
	case CompositeClear:
		back.status = emptyBounds
	case CompositeSrc, CompositeSrcOut:
		*back = src
	case CompositeDest, CompositeDestOut:
	case CompositeSrcIn, CompositeDestIn:
		back.intersect(src)
	default:
		back.union(src)
	}
}
