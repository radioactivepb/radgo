package color

import (
	stdcolor "image/color"
	"math"
	"sort"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Painter receives a colour glyph as drawing operations, in the order and
// with the meaning of HarfBuzz's hb_paint_funcs_t. Coordinates are in font
// units, y up. Every Push has a matching Pop.
//
// The current transform maps the coordinates of later calls into glyph
// space; clips and groups nest within it. Paint calls (Color, the
// gradients, Image) fill the whole current clip.
type Painter interface {
	// PushTransform multiplies the current transform by
	//
	//	| xx xy dx |
	//	| yx yy dy |
	PushTransform(xx, yx, xy, yy, dx, dy float32)
	// PopTransform undoes the last PushTransform.
	PopTransform()

	// ColorGlyph offers to draw colour glyph g itself (from a cache, say)
	// before its paint graph is walked. Return false to have it walked.
	ColorGlyph(g sfnt.GlyphID) bool

	// PushClipGlyph clips to the outline of glyph g.
	PushClipGlyph(g sfnt.GlyphID)
	// PushClipRect clips to a rectangle.
	PushClipRect(xmin, ymin, xmax, ymax float32)
	// PopClip undoes the last PushClipGlyph or PushClipRect.
	PopClip()

	// Color paints the clip with a solid colour. foreground is true when
	// c is the text colour from PaintOptions (with an alpha applied).
	Color(c stdcolor.NRGBA, foreground bool)
	// FillGlyph is PushClipGlyph(g), Color(c, foreground), PopClip()
	// in one call; painters can implement it as exactly that.
	FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, foreground bool)
	// Image paints a bitmap glyph. Return false if the format is not
	// supported.
	Image(img Image) bool

	// LinearGradient paints a COLR linear gradient: colour stop 0 at p0,
	// stop 1 at p1, constant along lines parallel to p0-p2. See
	// [ReduceLinearAnchors] for the two-point form.
	LinearGradient(cl *ColorLine, x0, y0, x1, y1, x2, y2 float32)
	// RadialGradient paints a two-circle gradient, as in the HTML canvas.
	RadialGradient(cl *ColorLine, x0, y0, r0, x1, y1, r1 float32)
	// SweepGradient paints a conic gradient around (cx, cy). Angles are
	// in radians, counter-clockwise from the positive x axis.
	SweepGradient(cl *ColorLine, cx, cy, startAngle, endAngle float32)

	// PushGroup starts an offscreen group that PopGroup composites onto
	// what lies below with mode. Push and pop receive the same mode.
	PushGroup(mode CompositeMode)
	// PopGroup ends the last group and composites it with mode.
	PopGroup(mode CompositeMode)
}

// CompositeMode is a COLR PaintComposite mode (the W3C compositing and
// blending modes).
type CompositeMode uint8

// Composite modes of PaintComposite: the Porter-Duff operators, then the
// separable and non-separable blend modes, in the COLR v1 order.
const (
	CompositeClear CompositeMode = iota
	CompositeSrc
	CompositeDest
	CompositeSrcOver
	CompositeDestOver
	CompositeSrcIn
	CompositeDestIn
	CompositeSrcOut
	CompositeDestOut
	CompositeSrcAtop
	CompositeDestAtop
	CompositeXor
	CompositePlus
	CompositeScreen
	CompositeOverlay
	CompositeDarken
	CompositeLighten
	CompositeColorDodge
	CompositeColorBurn
	CompositeHardLight
	CompositeSoftLight
	CompositeDifference
	CompositeExclusion
	CompositeMultiply
	CompositeHSLHue
	CompositeHSLSaturation
	CompositeHSLColor
	CompositeHSLLuminosity
)

// Extend says how a gradient continues past its first and last stops.
type Extend uint8

// Gradient extend modes: Pad repeats the end colours, Repeat tiles the
// gradient, Reflect tiles it mirrored.
const (
	ExtendPad Extend = iota
	ExtendRepeat
	ExtendReflect
)

// ColorStop is one stop of a gradient.
type ColorStop struct {
	Offset float32
	Color  stdcolor.NRGBA
	// Foreground is true when the colour is the text colour.
	Foreground bool
}

// ColorLine is the colour line of a gradient. It is valid only during the
// gradient call that receives it.
type ColorLine struct {
	c      *paintCtx
	d      data // the ColorLine table
	extend Extend
	n      int
	stride int // 6, or 10 for VarColorStop
}

// Extend returns how the gradient continues outside its stops.
func (cl *ColorLine) Extend() Extend { return cl.extend }

// Len returns the number of stops.
func (cl *ColorLine) Len() int { return cl.n }

// Stops appends the colour stops, in table order (not necessarily sorted
// by offset), to dst.
func (cl *ColorLine) Stops(dst []ColorStop) []ColorStop {
	for i := 0; i < cl.n; i++ {
		s := data(cl.d[3+cl.stride*i:])
		var v uint32 = noVar
		if cl.stride == 10 { // VarColorStop
			v = s.u32(6)
		}
		c, fg := cl.c.color(s.u16(2), cl.c.f2dot14(s, 4, v, 1))
		dst = append(dst, ColorStop{Offset: cl.c.f2dot14(s, 0, v, 0), Color: c, Foreground: fg})
	}
	// A gradient is one graph edge however long its colour line is, and
	// colour lines can be shared, so the stops are charged to the budget.
	*cl.c.budget -= 16 * int64(cl.n)
	return dst
}

// Image is a bitmap colour glyph.
type Image struct {
	// Data holds the encoded image; Format says how it is encoded. The
	// slice aliases the font data.
	Data   []byte
	Format string // "png"
	// Width and Height are the bitmap's size in pixels.
	Width, Height int
	// Extents places the image in font units: the image covers
	// x from XBearing to XBearing+Width and y from YBearing+Height
	// (Height is negative) to YBearing.
	Extents Extents
}

// Extents are glyph bounds in font units, as HarfBuzz reports them:
// YBearing is the top edge and Height is negative.
type Extents struct {
	XBearing, YBearing int32
	Width, Height      int32
}

// PaintOptions control [Font.Paint].
type PaintOptions struct {
	// Palette selects the CPAL palette; an invalid index uses palette 0.
	Palette int
	// Foreground is the text colour, used for palette index 0xFFFF.
	Foreground stdcolor.NRGBA
	// CustomColor, if set, overrides palette entries: it returns the
	// colour for a palette index and true, or false to use the palette.
	CustomColor func(index int) (stdcolor.NRGBA, bool)
	// Slant is a synthetic slant (x shear per unit of y), as HarfBuzz's
	// hb_font_set_synthetic_slant.
	Slant float32
	// PPEM selects the bitmap strike: the smallest at least this size,
	// or the largest. 0 picks the largest.
	PPEM int
	// NoClip leaves out the COLR version 1 clip box and the boundedness
	// check (HarfBuzz paints with them).
	NoClip bool
	// Walked, if not nil, has the number of paint tables visited added to
	// it, the ones the Painter gets no call for included. Paint visits at
	// most 16384 in one walk, and walks a glyph without a clip box twice.
	// A caller that paints many glyphs of an untrusted font can bound its
	// total work with it.
	//
	// Experimental: a counter that Paint writes to, for image/svg and
	// image/gfx/colorglyph; it may become another kind of limit.
	Walked *int64
}

// Limits from HarfBuzz (hb-limits.hh).
const (
	maxNestingLevel   = 64
	maxGraphEdgeCount = 16384
	budgetGlyph       = 1 << 24
)

// Paint draws glyph g's colour description with p and reports whether g
// has one. COLR glyphs come first, then sbix, then CBDT, as HarfBuzz.
// When it returns false p has not been called; draw the outline in the
// text colour instead.
func (f *Font) Paint(g sfnt.GlyphID, p Painter, opt *PaintOptions) bool {
	if opt == nil {
		opt = &PaintOptions{}
	}
	if !f.IsColorGlyph(g) {
		return false
	}
	if opt.Slant != 0 {
		p.PushTransform(1, 0, opt.Slant, 1, 0, 0)
	}
	ok := f.paintGlyph(uint32(g), p, opt, !opt.NoClip)
	if !ok {
		ok = f.paintBitmap(uint32(g), p, opt)
	}
	if opt.Slant != 0 {
		p.PopTransform()
	}
	return ok
}

func (f *Font) paintGlyph(g uint32, p Painter, opt *PaintOptions, clip bool) bool {
	return f.paintGlyphCtx(g, p, opt, clip, nil)
}

// paintGlyphCtx is COLR::paint_glyph. budget, if not nil, is the
// painter's own work budget, which the walk shares.
func (f *Font) paintGlyphCtx(g uint32, p Painter, opt *PaintOptions, clip bool, budget *int64) bool {
	t := &f.colr
	if !t.hasData() {
		return false
	}
	c := newPaintCtx(f, p, opt, budget)
	node := c.glyphs.enter()
	defer c.glyphs.leave()
	c.glyphs.visit(node, g)

	if t.version >= 1 {
		if paint := t.basePaint(g); paint != nil {
			isBounded := true
			var ext Extents
			if clip {
				var ok bool
				if ext, ok = t.clipBox(g); !ok {
					clip, isBounded = false, false
				}
				if !isBounded {
					var b boundedPainter
					b.bounded = true
					f.paintGlyph(g, &b, opt, false)
					isBounded = b.bounded
				}
			}
			p.PushTransform(1, 0, 0, 1, 0, 0) // the font transform: font units
			if clip {
				p.PushClipRect(float32(ext.XBearing), float32(ext.YBearing+ext.Height),
					float32(ext.XBearing+ext.Width), float32(ext.YBearing))
			}
			if isBounded {
				c.recurse(paint)
			}
			if clip {
				p.PopClip()
			}
			p.PopTransform()
			return true
		}
	}
	if rec, ok := t.baseGlyphRecord(g); ok {
		layers := t.layers(rec)
		for i := 0; i+4 <= len(layers); i += 4 {
			col, fg := c.color(layers.u16(i+2), 1)
			p.FillGlyph(sfnt.GlyphID(layers.u16(i)), col, fg)
		}
		return true
	}
	return false
}

// paintCtx is HarfBuzz's hb_paint_context_t.
type paintCtx struct {
	f          *Font
	p          Painter
	palette    data
	foreground stdcolor.NRGBA
	custom     func(int) (stdcolor.NRGBA, bool)
	glyphs     decycler
	layers     decycler
	depthLeft  int
	edgeCount  int
	budget     *int64 // shared with the painter's work, if it has one
	local      int64
	walked     *int64 // PaintOptions.Walked
}

func newPaintCtx(f *Font, p Painter, opt *PaintOptions, budget *int64) *paintCtx {
	pal := opt.Palette
	if pal < 0 || pal >= int(f.cpal.numPalettes) {
		pal = 0
	}
	c := &paintCtx{f: f, p: p, palette: f.cpal.paletteColors(pal), foreground: opt.Foreground,
		custom: opt.CustomColor, depthLeft: maxNestingLevel, edgeCount: maxGraphEdgeCount, budget: budget, local: budgetGlyph, walked: opt.Walked}
	if c.budget == nil {
		c.budget = &c.local
	}
	return c
}

// color resolves a palette index and an alpha multiplier.
func (c *paintCtx) color(index uint16, alpha float32) (stdcolor.NRGBA, bool) {
	col, fg := c.foreground, true
	if index != 0xFFFF {
		fg = false
		var ok bool
		if c.custom != nil {
			col, ok = c.custom(int(index))
		}
		if !ok {
			col = bgra(c.palette.u32(4 * int(index))) // missing entries are transparent
		}
	}
	a := min(max(alpha, 0), 1)
	col.A = uint8(math.Round(float64(float32(col.A) * a)))
	return col, fg
}

// recurse is hb_paint_context_t::recurse.
func (c *paintCtx) recurse(paint data) {
	if c.depthLeft <= 0 || c.edgeCount <= 0 || *c.budget < 0 {
		return
	}
	c.depthLeft--
	c.edgeCount--
	if c.walked != nil {
		*c.walked++
	}
	c.dispatch(paint)
	c.depthLeft++
}

// decycler is HarfBuzz's hb_decycler_t: Floyd's tortoise and hare over
// the current path of a depth-first walk. It finds a cycle eventually, not
// at once, using no memory beyond the path.
type decycler struct {
	awake    bool
	vals     []uint32
	tortoise int
}

func (d *decycler) enter() int {
	d.awake = !d.awake
	if len(d.vals) == 0 {
		d.vals = append(d.vals, 0)
		d.tortoise = 0
		return 0
	}
	if d.awake {
		d.tortoise++
	}
	d.vals = append(d.vals, 0)
	return len(d.vals) - 1
}

func (d *decycler) leave() {
	d.vals = d.vals[:len(d.vals)-1]
	if d.awake {
		d.tortoise--
	}
	d.awake = !d.awake
}

// visit records v at path position node and reports whether it is not
// part of a cycle.
func (d *decycler) visit(node int, v uint32) bool {
	d.vals[node] = v
	if d.tortoise == node {
		return true
	}
	return d.vals[d.tortoise] != v
}

// Transform helpers (hb_transform_t), in float32 as HarfBuzz.

func pushTranslate(p Painter, dx, dy float32) { p.PushTransform(1, 0, 0, 1, dx, dy) }

func pushScaleAroundCenter(p Painter, sx, sy, cx, cy float32) {
	var dx, dy float32
	if cx != 0 {
		dx = (1 - sx) * cx
	}
	if cy != 0 {
		dy = (1 - sy) * cy
	}
	p.PushTransform(sx, 0, 0, sy, dx, dy)
}

func sincos(a float32) (s, c float32) {
	s64, c64 := math.Sincos(float64(a))
	return float32(s64), float32(c64)
}

func pushRotateAroundCenter(p Painter, a, cx, cy float32) {
	s, c := sincos(a * math.Pi)
	p.PushTransform(c, s, -s, c, (1-c)*cx+s*cy, -s*cx+(1-c)*cy)
}

func tan32(a float32) float32 { return float32(math.Tan(float64(a))) }

func pushSkewAroundCenter(p Painter, sx, sy, cx, cy float32) {
	skewX, skewY := -sx*math.Pi, sy*math.Pi
	if skewX != 0 {
		skewX = tan32(skewX)
	}
	if skewY != 0 {
		skewY = tan32(skewY)
	}
	var dx, dy float32
	if cy != 0 {
		dx = -skewX * cy
	}
	if cx != 0 {
		dy = -skewY * cx
	}
	p.PushTransform(1, skewY, skewX, 1, dx, dy)
}

// ReduceLinearAnchors turns a COLR linear gradient's three points into the
// two of an ordinary linear gradient (stop 0 at p0, stop 1 at p1),
// projecting p1 onto the normal of p0-p2, as hb_paint_reduce_linear_anchors.
func ReduceLinearAnchors(x0, y0, x1, y1, x2, y2 float32) (rx0, ry0, rx1, ry1 float32) {
	q2x, q2y := x2-x0, y2-y0
	s := q2x*q2x + q2y*q2y
	if s < 1e-6 {
		return x0, y0, x1, y1
	}
	q1x, q1y := x1-x0, y1-y0
	// P1 on the line through P0 and P2 has its foot at P0, which the
	// arithmetic below only comes close to.
	if q1x*q2y == q1y*q2x {
		return x0, y0, x0, y0
	}
	k := (q2x*q1x + q2y*q1y) / s
	return x0, y0, x1 - k*q2x, y1 - k*q2y
}

// NormalizeColorLine sorts stops by offset, keeping the order of equal
// offsets (hard stops), and rescales their offsets to 0..1, as
// hb_paint_normalize_color_line. It returns the original offsets of the
// first and last stop, so the gradient's geometry can be moved to match:
// the point at original offset t moves to (t-lo)/(hi-lo).
func NormalizeColorLine(stops []ColorStop) (lo, hi float32) {
	if len(stops) == 0 {
		return 0, 0
	}
	sort.SliceStable(stops, func(i, j int) bool { return stops[i].Offset < stops[j].Offset })
	lo, hi = stops[0].Offset, stops[len(stops)-1].Offset
	if lo != hi {
		for i := range stops {
			stops[i].Offset = (stops[i].Offset - lo) / (hi - lo)
		}
	}
	return lo, hi
}
