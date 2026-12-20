package text

import (
	"bytes"
	"image"
	stdcolor "image/color"
	"image/png"
	"math"

	fontcolor "git.radon.win/radon/radgo/radlib/font/color"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Colour glyphs (emoji) come from radlib-go font/color: COLR versions 0
// and 1 are painted with gfx paths, gradients and layers; sbix and CBDT
// bitmaps are decoded from PNG and scaled. The Renderer caches each
// glyph as a small premultiplied image per device size.

// IsColor reports whether the font has colour glyphs.
func (f *Font) IsColor() bool { return f.col != nil }

// IsColorGlyph reports whether glyph id has a colour description: a
// COLR version 0 or 1 paint, or an sbix or CBDT bitmap. Such glyphs are
// drawn with [Font.DrawColorGlyph]; others are plain outlines.
func (f *Font) IsColorGlyph(id sfnt.GlyphID) bool { return f.isColorGlyph(id) }

// isColorGlyph reports whether glyph id is drawn in colour.
func (f *Font) isColorGlyph(id sfnt.GlyphID) bool {
	return f.col != nil && f.col.IsColorGlyph(id)
}

// ColorGlyphBounds returns the box colour glyph id covers when drawn with
// an em size of size by [Font.DrawColorGlyph], relative to the pen on the
// baseline, y down, in the same units as size. The box is the font's
// own: the bitmap's extents, or the COLR clip box, or else the painted
// area, as HarfBuzz's hb_font_get_glyph_extents gives it. An app that
// fits a glyph into a cell scales size by the cell over this box.
//
// size also picks the bitmap strike (the smallest at least size pixels
// per em), so call it with the device size when the canvas is scaled.
// It returns false when id has no colour description or no bounds.
func (f *Font) ColorGlyphBounds(id sfnt.GlyphID, size float64) (gfx.Rect, bool) {
	if !f.isColorGlyph(id) || !(size > 0) || math.IsInf(size, 0) {
		return gfx.Rect{}, false
	}
	ext, ok := f.col.Extents(id, &fontcolor.PaintOptions{PPEM: ppemOf(size)})
	if !ok || ext.Width <= 0 || ext.Height >= 0 {
		return gfx.Rect{}, false
	}
	k := size / f.upem
	return gfx.Rect{
		X: float64(ext.XBearing) * k,
		Y: -float64(ext.YBearing) * k,
		W: float64(ext.Width) * k,
		H: -float64(ext.Height) * k,
	}, true
}

// DrawColorGlyph paints colour glyph id of f onto c with an em size of
// size and the pen at (x, y) on the baseline, all in c's user space: the
// canvas's current transform (scale, rotation, clip) applies, as it does
// for [Renderer.DrawRun]. COLR version 0 and 1 glyphs are painted with
// gfx paths, gradients and layers, so they stay sharp at any size;
// sbix and CBDT bitmaps take the smallest strike at least the device
// size (else the largest) and are scaled, reduced by whole factors first
// so that shrinking does not alias. fg is the colour for palette index
// 0xFFFF (the text colour).
//
// The glyph is painted on a surface of its own, the size of its bounds
// in device pixels (as [Font.ColorGlyphBounds] gives them, plus a pixel,
// within c's clip), which is then drawn onto c once. So the glyph blends
// with c as one image, under c's alpha, blend mode and clip, and the
// time and memory it costs follow the glyph's size, never the canvas's.
//
// It reports whether it drew a colour description: false, with nothing
// drawn, when id has none (the caller then fills the outline). It also
// reports false, with nothing drawn, for a glyph that would cost more
// than a fixed budget to paint: more than 16 groups (COLR PaintComposite
// layers) open at once, more than 16 Mi pixels in the glyph's surface
// and its open groups, more than 256 Ki outline segments, or more than
// 64 Mi units of work in all. A unit is a pixel filled with a colour,
// clipped or composited; gradients, blend modes and the edges of
// outlines count as several. A font made to be slow goes over the
// budget, and so can a real glyph that is both very large and very
// complex: a glyph 1000 pixels a side may cover its whole box sixty
// times in flat colour, or a dozen times through clips and gradients,
// and one of more than 16 Mi pixels (4096 x 4096) is never painted,
// nor one with a colour line of 65535 stops. The caller then fills the
// glyph's outline as for any other glyph, as the Renderer does; a COLR
// base glyph's own outline is often empty, and then that draws nothing.
//
// It keeps no cache of the painted glyph: an app that draws the same
// glyph often (a terminal's cells) paints it once onto a [gfx.Surface]
// and draws that. Bitmap glyphs are decoded once, though: f keeps its
// decoded bitmaps, up to 16 MiB of them, and a bitmap of more than
// 1024 pixels a side draws nothing.
// f may be used from many goroutines at once; c is for one goroutine at
// a time.
func (f *Font) DrawColorGlyph(c gfx.Canvas, id sfnt.GlyphID, size, x, y float64, fg gfx.Color) bool {
	if !f.isColorGlyph(id) {
		return false
	}
	if !(size > 0) || math.IsInf(size, 0) {
		return true
	}
	m := c.Transform()
	k := size / f.upem
	xf := gfx.Affine{A: k, D: -k, E: x, F: y}.Then(m)
	ppem := size * math.Hypot(m.A, m.B)
	ext, bounded := f.colorExtents(id, ppem)
	return paintColor(c, f, id, xf, ppem, fg, ext, bounded, false)
}

// ppemOf is the bitmap strike size for an em of size pixels.
func ppemOf(size float64) int { return int(math.Ceil(min(size, 1<<20))) }

// maxColorGlyph caps the side of a cached colour glyph, in device
// pixels; bigger ones are painted each time they are drawn.
const maxColorGlyph = 512

// Budget for painting one colour glyph. radlib bounds the paint walk (64
// levels, 16384 edges) but each operation is real work here, so a 1 KB
// COLR table could ask for minutes of CPU and gigabytes of layers
// (radui-go #77). A glyph over budget draws nothing and reports false,
// so callers fill its outline instead.
//
// Work is counted in units of a few nanoseconds: one for a pixel that
// is filled with a colour, clipped or composited, and the weights below
// for what costs more than that. Real colour fonts nest a few groups and
// paint a few hundred layers at most; the work cap is 64 layers covering
// the whole box of a 1000 px glyph, or half that many clipped to a shape
// (a clipped fill counts its clip and its fill). See DECISIONS.md for
// the measured worst cases.
const (
	colorMaxGroups      = 16      // groups (PaintComposite layers) open at once
	colorMaxGroupPixels = 1 << 24 // pixels in the glyph's surface and open groups (64 MiB)
	colorMaxWork        = 1 << 26 // units of work in all
	colorMaxSegments    = 1 << 18 // outline segments loaded, over the glyphs used

	colorOpWork       = 256  // any operation: state, a path, a call into gfx
	colorRowWork      = 8    // a row of pixels, however short
	colorEdgeWork     = 32   // an edge of a flattened outline, or a segment loaded
	colorCrossWork    = 2    // a row or column an edge crosses
	colorGradientWork = 8192 // a gradient's colour table
	colorStopWork     = 1024 // a stop of a colour line, read, sorted and copied
	colorSweepWork    = 256  // a stop of a sweep gradient, again, for resampling it
	colorLinearWork   = 2    // a pixel of a linear gradient
	colorRadialWork   = 4    // a pixel of a radial gradient
	colorConicWork    = 6    // a pixel of a sweep gradient
	colorDuffWork     = 8    // a pixel composited by a Porter-Duff operator but SrcOver
	colorBlendWork    = 16   // a pixel composited in a separable blend mode
	colorHSLWork      = 24   // a pixel composited in a hue, saturation, colour or luminosity mode
)

// colorOutline is a glyph's outline as a path in font units, y up, with
// what it takes to cost a fill of it under any transform.
type colorOutline struct {
	path   gfx.Path
	b      gfx.Rect // the path's bounds
	lines  int      // lines, with the ones that close contours
	curves int
	bend   float64 // sum over the curves of the root of their flatness, in font units
	length float64 // of the control polygon, in font units
}

// colorPainter draws a colour glyph's paint operations onto a canvas.
// Every push saves the canvas state and every pop restores it, so the
// transform, clip and group stacks nest as HarfBuzz nests them.
//
// With dry set it draws nothing and counts the work of each operation
// against the budget above, from the device bounds of the clip it
// tracks, so paintColor can find a glyph over budget before drawing any
// of it. Outlines are loaded once per glyph and kept for the pass that
// paints.
type colorPainter struct {
	c    gfx.Canvas
	f    *Font
	st   []paintLevel
	out  sfnt.Outline
	path gfx.Path
	stop []fontcolor.ColorStop
	outs map[sfnt.GlyphID]*colorOutline

	dry  bool
	root image.Rectangle // device pixels the glyph may paint
	tol  float64         // the canvas's flattening tolerance

	groups int   // groups open
	live   int64 // pixels in the open groups
	peak   int64 // the most pixels in open groups at once
	work   int64 // units of work so far
	segs   int64 // outline segments loaded
	over   bool  // the budget is spent
	drew   bool  // something was filled inside the clip
}

// paintLevel is one push of the painter's stack.
type paintLevel struct {
	xf    gfx.Affine      // font units to device pixels
	box   image.Rectangle // device bounds of the clip
	group int64           // pixels of the group this push opened, or -1
}

func (p *colorPainter) top() gfx.Affine { return p.st[len(p.st)-1].xf }

func (p *colorPainter) box() image.Rectangle { return p.st[len(p.st)-1].box }

func area(r image.Rectangle) int64 {
	if r.Empty() {
		return 0
	}
	return int64(r.Dx()) * int64(r.Dy())
}

// rows is the work of touching r's pixels row by row.
func rows(r image.Rectangle) int64 {
	if r.Empty() {
		return 0
	}
	return int64(r.Dx()+colorRowWork) * int64(r.Dy())
}

// charge counts n units of work. Only the dry pass counts: the pass
// that paints repeats a walk already known to fit.
func (p *colorPainter) charge(n int64) {
	if !p.dry {
		return
	}
	p.work += n
	if p.work > colorMaxWork || p.work < 0 {
		p.over = true
	}
}

// hull returns the device bounds of the rectangle (x0, y0)-(x1, y1) in
// the current user space, within the glyph's own pixels.
func (p *colorPainter) hull(x0, y0, x1, y1 float64) image.Rectangle {
	m := p.top()
	pts := [4]gfx.Point{m.Apply(gfx.Pt(x0, y0)), m.Apply(gfx.Pt(x1, y0)), m.Apply(gfx.Pt(x0, y1)), m.Apply(gfx.Pt(x1, y1))}
	bx0, by0, bx1, by1 := pts[0].X, pts[0].Y, pts[0].X, pts[0].Y
	for _, q := range pts[1:] {
		bx0, by0 = math.Min(bx0, q.X), math.Min(by0, q.Y)
		bx1, by1 = math.Max(bx1, q.X), math.Max(by1, q.Y)
	}
	r := p.root
	// Clamped before converting, so huge or NaN coordinates from a
	// hostile transform stay in range; NaN counts as everything.
	clamp := func(v float64, lo, hi, nan int) int {
		switch {
		case v != v:
			return nan
		case v <= float64(lo):
			return lo
		case v >= float64(hi):
			return hi
		}
		return int(v)
	}
	return image.Rect(
		clamp(math.Floor(bx0), r.Min.X, r.Max.X, r.Min.X),
		clamp(math.Floor(by0), r.Min.Y, r.Max.Y, r.Min.Y),
		clamp(math.Ceil(bx1), r.Min.X, r.Max.X, r.Max.X),
		clamp(math.Ceil(by1), r.Min.Y, r.Max.Y, r.Max.Y),
	)
}

// raster counts rasterizing a shape with device bounds h (from hull),
// and outline o if it is a glyph, and returns the part inside the clip.
// gfx rasterizes the rows inside the clip across the shape's whole
// width on its surface, which is why the glyph is painted on a surface
// of its own size: h is never wider than that.
func (p *colorPainter) raster(h image.Rectangle, o *colorOutline) image.Rectangle {
	vis := h.Intersect(p.box())
	if !vis.Empty() {
		p.charge(rows(image.Rect(h.Min.X, vis.Min.Y, h.Max.X, vis.Max.Y)))
	}
	p.charge(colorOpWork)
	if o == nil || !p.dry {
		return vis
	}
	// The edges gfx flattens the outline into, as its flatten counts
	// them (at most 1000 a curve), from the transform's norm; a NaN
	// counts as the most.
	m := p.top()
	norm := math.Sqrt(m.A*m.A + m.B*m.B + m.C*m.C + m.D*m.D)
	most := 999 * float64(o.curves)
	extra := math.Sqrt(norm/p.tol) * o.bend
	if !(extra <= most) {
		extra = most
	}
	edges := float64(o.lines+o.curves) + extra
	// Each edge is also walked across the rows and columns it crosses:
	// at most the outline's length, and at most the surface per edge.
	cross := edges * float64(vis.Dy()+p.root.Dx())
	if l := math.Sqrt2 * norm * o.length; l < cross {
		cross = l
	}
	p.charge(int64(colorEdgeWork*edges + colorCrossWork*cross))
	return vis
}

// clipTo narrows the clip bounds of the top level to r.
func (p *colorPainter) clipTo(r image.Rectangle) {
	l := &p.st[len(p.st)-1]
	l.box = l.box.Intersect(r)
}

func (p *colorPainter) push(m gfx.Affine) {
	if !p.dry {
		p.c.Save()
		p.c.Concat(m)
	}
	p.st = append(p.st, paintLevel{xf: m.Then(p.top()), box: p.box(), group: -1})
}

// pop undoes the last push, or the last PushGroup, which saved twice.
func (p *colorPainter) pop() {
	if len(p.st) <= 1 {
		return
	}
	l := p.st[len(p.st)-1]
	p.st = p.st[:len(p.st)-1]
	if l.group >= 0 {
		p.groups--
		p.live -= l.group
		if !p.dry {
			p.c.Restore() // the layer
		}
	}
	if !p.dry {
		p.c.Restore()
	}
}

func (p *colorPainter) PushTransform(xx, yx, xy, yy, dx, dy float32) {
	p.push(gfx.Affine{A: float64(xx), B: float64(yx), C: float64(xy), D: float64(yy), E: float64(dx), F: float64(dy)})
}

func (p *colorPainter) PopTransform() { p.pop() }

func (p *colorPainter) ColorGlyph(sfnt.GlyphID) bool { return false }

// noOutline is the outline of a glyph that has none, or that the budget
// did not stretch to.
var noOutline = new(colorOutline)

// outline returns glyph g's outline, loading it the first time the
// glyph is used: a COLR table may use one outline in thousands of
// layers. The dry pass loads and counts them; the pass that paints
// finds them here. Once the budget is spent nothing more is loaded.
func (p *colorPainter) outline(g sfnt.GlyphID) *colorOutline {
	if o, ok := p.outs[g]; ok {
		return o
	}
	if p.over || !p.dry {
		return noOutline
	}
	if p.outs == nil {
		p.outs = make(map[sfnt.GlyphID]*colorOutline)
	}
	p.out.Segments = p.out.Segments[:0]
	if p.f.sf.LoadGlyph(g, &p.out) != nil || len(p.out.Segments) == 0 {
		p.outs[g] = noOutline
		return noOutline
	}
	p.segs += int64(len(p.out.Segments))
	p.charge(colorEdgeWork * int64(len(p.out.Segments)))
	if p.segs > colorMaxSegments {
		p.over = true
	}
	if p.over {
		return noOutline
	}
	o := new(colorOutline)
	pt := func(q sfnt.Point) gfx.Point { return gfx.Pt(float64(q.X), float64(q.Y)) }
	var start, last gfx.Point
	open := false
	line := func(to gfx.Point) {
		o.lines++
		o.length += to.Sub(last).Len()
		last = to
	}
	end := func() {
		if open {
			line(start) // the closing line
			o.path.Close()
		}
	}
	for _, s := range p.out.Segments {
		switch s.Op {
		case sfnt.MoveTo:
			end()
			start = pt(s.Args[0])
			last = start
			o.path.MoveTo(start.X, start.Y)
			open = true
		case sfnt.LineTo:
			q := pt(s.Args[0])
			o.path.LineTo(q.X, q.Y)
			line(q)
		case sfnt.QuadTo:
			c, e := pt(s.Args[0]), pt(s.Args[1])
			o.path.QuadTo(c.X, c.Y, e.X, e.Y)
			// As gfx's flatten measures a curve's flatness.
			o.curves++
			o.bend += math.Sqrt(last.Sub(c.Mul(2)).Add(e).Len() / 4)
			o.length += c.Sub(last).Len() + e.Sub(c).Len()
			last = e
		case sfnt.CubicTo:
			a, b, e := pt(s.Args[0]), pt(s.Args[1]), pt(s.Args[2])
			o.path.CubicTo(a.X, a.Y, b.X, b.Y, e.X, e.Y)
			o.curves++
			d1 := last.Sub(a.Mul(2)).Add(b).Len()
			d2 := a.Sub(b.Mul(2)).Add(e).Len()
			o.bend += math.Sqrt(0.75 * math.Max(d1, d2))
			o.length += a.Sub(last).Len() + b.Sub(a).Len() + e.Sub(b).Len()
			last = e
		}
	}
	end()
	if o.path.Empty() {
		o = noOutline
	} else {
		o.b = o.path.Bounds() // the control points' hull holds the curves
	}
	p.outs[g] = o
	return o
}

// bounds returns o's device bounds within the glyph's own pixels.
func (p *colorPainter) bounds(o *colorOutline) image.Rectangle {
	if o == noOutline {
		return image.Rectangle{}
	}
	return p.hull(o.b.X, o.b.Y, o.b.X+o.b.W, o.b.Y+o.b.H)
}

func (p *colorPainter) PushClipGlyph(g sfnt.GlyphID) {
	p.push(gfx.Identity)
	o := p.outline(g)
	p.clipTo(p.raster(p.bounds(o), o))
	if !p.dry {
		p.c.ClipPath(&o.path) // an empty path clips everything
	}
}

func (p *colorPainter) PushClipRect(xmin, ymin, xmax, ymax float32) {
	p.push(gfx.Identity)
	p.clipTo(p.raster(p.hull(float64(xmin), float64(ymin), float64(xmax), float64(ymax)), nil))
	if p.dry {
		return
	}
	p.path.Reset()
	p.path.Rect(gfx.Rect{X: float64(xmin), Y: float64(ymin), W: float64(xmax - xmin), H: float64(ymax - ymin)})
	p.c.ClipPath(&p.path)
}

func (p *colorPainter) PopClip() { p.pop() }

func nrgba(c stdcolor.NRGBA) gfx.Color { return gfx.Color{R: c.R, G: c.G, B: c.B, A: c.A} }

// fill paints the clip: its device bounds and a pixel around, as a
// path in the current user space. It is the clip that shapes the
// paint, so any path that covers it paints the same pixels, and this
// one costs gfx no more than the clip's own pixels. Gradients call it
// with their paint and what a pixel of it costs, Color with a gfx.Color.
func (p *colorPainter) fill(paint gfx.Paint, weight int64) {
	b := p.box()
	p.charge(colorOpWork + weight*rows(b))
	if b.Empty() {
		return
	}
	p.drew = true
	if p.dry {
		return
	}
	inv, ok := p.top().Invert()
	if !ok {
		return
	}
	b = b.Inset(-1)
	p.path.Reset()
	for i, q := range [4]image.Point{b.Min, {X: b.Max.X, Y: b.Min.Y}, b.Max, {X: b.Min.X, Y: b.Max.Y}} {
		u := inv.Apply(gfx.Pt(float64(q.X), float64(q.Y)))
		if i == 0 {
			p.path.MoveTo(u.X, u.Y)
		} else {
			p.path.LineTo(u.X, u.Y)
		}
	}
	p.path.Close()
	p.c.Fill(&p.path, paint)
}

func (p *colorPainter) Color(c stdcolor.NRGBA, _ bool) { p.fill(nrgba(c), 1) }

func (p *colorPainter) FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, _ bool) {
	o := p.outline(g)
	if o == noOutline {
		return
	}
	if !p.raster(p.bounds(o), o).Empty() {
		p.drew = true
	}
	if !p.dry {
		p.c.Fill(&o.path, nrgba(c))
	}
}

// stops reads a colour line as gfx stops over [lo, hi], sorted. The
// stops are charged before the line is read and sorted, as a font can
// give every gradient 65535 stops in any order; once the counting pass
// is over budget it reads none, and its callers then paint nothing.
func (p *colorPainter) stops(cl *fontcolor.ColorLine) (stops []gfx.Stop, lo, hi float64, spread gfx.Spread) {
	p.charge(colorStopWork * int64(cl.Len()))
	if p.dry && p.over {
		return nil, 0, 0, 0
	}
	p.stop = cl.Stops(p.stop[:0])
	// Sorts the stops and rescales them to 0..1.
	l, h := fontcolor.NormalizeColorLine(p.stop)
	lo, hi = float64(l), float64(h)
	for _, s := range p.stop {
		o := float64(s.Offset)
		if hi == lo {
			o = 0
		}
		stops = append(stops, gfx.Stop{Offset: o, Color: nrgba(s.Color)})
	}
	switch cl.Extend() {
	case fontcolor.ExtendRepeat:
		spread = gfx.Repeat
	case fontcolor.ExtendReflect:
		spread = gfx.Reflect
	}
	return stops, lo, hi, spread
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

// gradient fills the clip with a gradient, whose colour table gfx
// builds anew each time.
func (p *colorPainter) gradient(paint gfx.Paint, weight int64) {
	p.charge(colorGradientWork)
	p.fill(paint, weight)
}

func (p *colorPainter) LinearGradient(cl *fontcolor.ColorLine, x0, y0, x1, y1, x2, y2 float32) {
	stops, lo, hi, spread := p.stops(cl)
	if len(stops) == 0 {
		return
	}
	ax, ay, bx, by := fontcolor.ReduceLinearAnchors(x0, y0, x1, y1, x2, y2)
	a := gfx.Pt(float64(ax), float64(ay))
	b := gfx.Pt(float64(bx), float64(by))
	if hi == lo {
		p.fill(stops[len(stops)-1].Color, 1)
		return
	}
	p.gradient(gfx.LinearGradient{
		Start:  gfx.Pt(lerp(a.X, b.X, lo), lerp(a.Y, b.Y, lo)),
		End:    gfx.Pt(lerp(a.X, b.X, hi), lerp(a.Y, b.Y, hi)),
		Stops:  stops,
		Spread: spread,
		// COLR colour lines interpolate unpremultiplied, as HarfBuzz's
		// cairo painter and Skia do.
		Unpremultiplied: true,
	}, colorLinearWork)
}

func (p *colorPainter) RadialGradient(cl *fontcolor.ColorLine, x0, y0, r0, x1, y1, r1 float32) {
	stops, lo, hi, spread := p.stops(cl)
	if len(stops) == 0 {
		return
	}
	c0, c1 := gfx.Pt(float64(x0), float64(y0)), gfx.Pt(float64(x1), float64(y1))
	if hi == lo {
		p.fill(stops[len(stops)-1].Color, 1)
		return
	}
	p.gradient(gfx.RadialGradient{
		C0: gfx.Pt(lerp(c0.X, c1.X, lo), lerp(c0.Y, c1.Y, lo)), R0: max(0, lerp(float64(r0), float64(r1), lo)),
		C1: gfx.Pt(lerp(c0.X, c1.X, hi), lerp(c0.Y, c1.Y, hi)), R1: max(0, lerp(float64(r0), float64(r1), hi)),
		Stops: stops, Spread: spread, Unpremultiplied: true,
	}, colorRadialWork)
}

// SweepGradient becomes a conic gradient around the whole circle, its
// colour line resampled with the line's extend mode outside the sweep.
func (p *colorPainter) SweepGradient(cl *fontcolor.ColorLine, cx, cy, start, end float32) {
	stops, lo, hi, spread := p.stops(cl)
	if len(stops) == 0 {
		return
	}
	a0 := float64(start) + lo*float64(end-start)
	a1 := float64(start) + hi*float64(end-start)
	if a0 == a1 || math.IsNaN(a0) || math.IsNaN(a1) {
		p.fill(stops[len(stops)-1].Color, 1)
		return
	}
	// On top of colorStopWork, which stops charged: the line is
	// resampled at 257 angles.
	p.charge(colorSweepWork * int64(len(stops)))
	if p.dry {
		p.gradient(nil, colorConicWork)
		return
	}
	// The colour at angle a (radians from a0, around once).
	at := func(t float64) gfx.Color {
		switch spread {
		case gfx.Repeat:
			t -= math.Floor(t)
		case gfx.Reflect:
			t = math.Mod(math.Abs(t), 2)
			if t > 1 {
				t = 2 - t
			}
		default:
			t = max(0, min(t, 1))
		}
		return colorAt(stops, t)
	}
	const n = 256
	out := make([]gfx.Stop, 0, n+1)
	for i := 0; i <= n; i++ {
		ang := 2 * math.Pi * float64(i) / n
		out = append(out, gfx.Stop{Offset: float64(i) / n, Color: at(ang / (a1 - a0))})
	}
	p.gradient(gfx.ConicGradient{Center: gfx.Pt(float64(cx), float64(cy)), Angle: a0, Stops: out, Unpremultiplied: true}, colorConicWork)
}

// colorAt interpolates sorted stops at t in [0, 1], unpremultiplied.
func colorAt(stops []gfx.Stop, t float64) gfx.Color {
	if t <= stops[0].Offset {
		return stops[0].Color
	}
	for i := 1; i < len(stops); i++ {
		if t <= stops[i].Offset {
			a, b := stops[i-1], stops[i]
			f := 0.0
			if b.Offset > a.Offset {
				f = (t - a.Offset) / (b.Offset - a.Offset)
			}
			mix := func(x, y uint8) uint8 { return uint8(math.Round(lerp(float64(x), float64(y), f))) }
			return gfx.Color{R: mix(a.Color.R, b.Color.R), G: mix(a.Color.G, b.Color.G), B: mix(a.Color.B, b.Color.B), A: mix(a.Color.A, b.Color.A)}
		}
	}
	return stops[len(stops)-1].Color
}

var compositeModes = [...]gfx.BlendMode{
	fontcolor.CompositeSrc:           gfx.Src,
	fontcolor.CompositeSrcOver:       gfx.SrcOver,
	fontcolor.CompositeDestOver:      gfx.DstOver,
	fontcolor.CompositeSrcIn:         gfx.SrcIn,
	fontcolor.CompositeDestIn:        gfx.DstIn,
	fontcolor.CompositeSrcOut:        gfx.SrcOut,
	fontcolor.CompositeDestOut:       gfx.DstOut,
	fontcolor.CompositeSrcAtop:       gfx.SrcAtop,
	fontcolor.CompositeDestAtop:      gfx.DstAtop,
	fontcolor.CompositeXor:           gfx.Xor,
	fontcolor.CompositePlus:          gfx.Plus,
	fontcolor.CompositeScreen:        gfx.Screen,
	fontcolor.CompositeOverlay:       gfx.Overlay,
	fontcolor.CompositeDarken:        gfx.Darken,
	fontcolor.CompositeLighten:       gfx.Lighten,
	fontcolor.CompositeColorDodge:    gfx.ColorDodge,
	fontcolor.CompositeColorBurn:     gfx.ColorBurn,
	fontcolor.CompositeHardLight:     gfx.HardLight,
	fontcolor.CompositeSoftLight:     gfx.SoftLight,
	fontcolor.CompositeDifference:    gfx.Difference,
	fontcolor.CompositeExclusion:     gfx.Exclusion,
	fontcolor.CompositeMultiply:      gfx.Multiply,
	fontcolor.CompositeHSLHue:        gfx.Hue,
	fontcolor.CompositeHSLSaturation: gfx.Saturation,
	fontcolor.CompositeHSLColor:      gfx.ColorMode,
	fontcolor.CompositeHSLLuminosity: gfx.Luminosity,
}

func (p *colorPainter) PushGroup(mode fontcolor.CompositeMode) {
	// A layer covers the clip; under the modes that clear what they do
	// not cover, the whole glyph (gfx's unbounded modes).
	gb := p.box()
	switch mode {
	case fontcolor.CompositeClear, fontcolor.CompositeSrc, fontcolor.CompositeSrcIn,
		fontcolor.CompositeSrcOut, fontcolor.CompositeDestIn, fontcolor.CompositeDestAtop:
		gb = p.root
	}
	px := area(gb)
	p.st = append(p.st, paintLevel{xf: p.top(), box: p.box(), group: px})
	p.groups++
	p.live += px
	p.peak = max(p.peak, p.live)
	// Made, then composited: plainly for SrcOver, pixel by pixel in
	// floating point for the rest.
	weight := int64(colorBlendWork)
	switch {
	case mode == fontcolor.CompositeSrcOver || mode == fontcolor.CompositeDest:
		weight = 1
	case mode <= fontcolor.CompositePlus:
		weight = colorDuffWork
	case mode >= fontcolor.CompositeHSLHue:
		weight = colorHSLWork
	}
	p.charge(colorOpWork + (1+weight)*rows(gb))
	if p.groups > colorMaxGroups || p.live > colorMaxGroupPixels {
		p.over = true
	}
	if p.dry {
		return
	}
	p.c.Save()
	switch {
	case mode == fontcolor.CompositeClear:
		p.c.SaveLayer(0, gfx.Src) // replaces what is below with nothing
	case mode == fontcolor.CompositeDest:
		p.c.SaveLayer(0, gfx.SrcOver) // leaves it
	case int(mode) < len(compositeModes):
		p.c.SaveLayer(1, compositeModes[mode])
	default:
		p.c.SaveLayer(1, gfx.SrcOver)
	}
}

func (p *colorPainter) PopGroup(fontcolor.CompositeMode) { p.pop() }

// Image draws a bitmap glyph, reduced by whole factors first when it is
// much bigger than drawn, so that downscaling does not alias.
func (p *colorPainter) Image(img fontcolor.Image) bool {
	if img.Format != "png" || img.Width <= 0 || img.Height <= 0 {
		return false
	}
	p.charge(colorOpWork + rows(p.box()))
	if !p.box().Empty() {
		p.drew = true
	}
	if p.dry {
		return true
	}
	src := p.f.bitmap(img.Data, 1)
	if src == nil {
		return true // a broken or oversized bitmap draws nothing
	}
	e := img.Extents
	fw, fh := float64(e.Width), -float64(e.Height)
	if fw <= 0 || fh <= 0 {
		return true
	}
	// Image pixel (u, v) to font units, y up.
	m := gfx.Affine{A: fw / float64(src.W), D: -fh / float64(src.H), E: float64(e.XBearing), F: float64(e.YBearing)}
	dev := m.Then(p.top())
	sx := math.Hypot(dev.A, dev.B)
	sy := math.Hypot(dev.C, dev.D)
	if k := int(math.Floor(1 / max(sx, sy, 1e-9))); k >= 2 {
		src = p.f.bitmap(img.Data, min(k, 64))
	}
	p.push(m)
	p.c.DrawImage(src, gfx.Rect{W: float64(img.Width), H: float64(img.Height)})
	p.pop()
	return true
}

// decodePNG decodes a PNG into a premultiplied surface. It refuses one
// more than maxBitmapSide pixels a side before decoding it.
func decodePNG(b []byte) (*gfx.Surface, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width > maxBitmapSide || cfg.Height > maxBitmapSide {
		return nil, image.ErrFormat
	}
	pngDecodes.Add(1)
	im, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r := im.Bounds()
	s := gfx.NewSurface(r.Dx(), r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := s.Pix[(y-r.Min.Y)*s.Stride:]
		for x := r.Min.X; x < r.Max.X; x++ {
			cr, cg, cb, ca := im.At(x, y).RGBA() // premultiplied, 16 bits
			i := (x - r.Min.X) * 4
			row[i], row[i+1], row[i+2], row[i+3] = uint8(cb>>8), uint8(cg>>8), uint8(cr>>8), uint8(ca>>8)
		}
	}
	return s, nil
}

// reduce shrinks s by a whole factor k, averaging k×k blocks.
func reduce(s *gfx.Surface, k int) *gfx.Surface {
	w, h := max(1, s.W/k), max(1, s.H/k)
	out := gfx.NewSurface(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var sum [4]int
			n := 0
			for yy := y * k; yy < min(s.H, y*k+k); yy++ {
				for xx := x * k; xx < min(s.W, x*k+k); xx++ {
					q := s.Pix[yy*s.Stride+xx*4:]
					sum[0], sum[1], sum[2], sum[3] = sum[0]+int(q[0]), sum[1]+int(q[1]), sum[2]+int(q[2]), sum[3]+int(q[3])
					n++
				}
			}
			o := out.Pix[y*out.Stride+x*4:]
			for c := range 4 {
				o[c] = uint8((sum[c] + n/2) / n)
			}
		}
	}
	return out
}

// paintColor paints colour glyph id of f, with xf mapping font units, y
// up, to c's device pixels. It reports whether the glyph had a colour
// description that fit the budget; when it reports false nothing was
// drawn.
//
// The glyph is painted on a surface of its own, the size of its bounds
// plus a pixel (as the Renderer's cache is) within c's clip, and that
// is drawn onto c once. gfx's cost for a shape follows the shape's
// extent on the surface it is drawn on, so this is what keeps the work
// to the glyph's size on any canvas. With direct set, c is already
// such a surface (the Renderer's cache) and is painted on directly.
//
// ext is the glyph's bounds in font units from colorExtents, if bounded.
func paintColor(c gfx.Canvas, f *Font, id sfnt.GlyphID, xf gfx.Affine, ppem float64, fg gfx.Color, ext fontcolor.Extents, bounded, direct bool) bool {
	ok, _ := colorPaint(c, f, id, xf, ppem, fg, ext, bounded, direct)
	return ok
}

// colorExtents returns colour glyph id's bounds in font units, if it
// has any. radlib walks the glyph's whole paint for them when the font
// gives no clip box, so callers ask once per glyph they paint.
func (f *Font) colorExtents(id sfnt.GlyphID, ppem float64) (fontcolor.Extents, bool) {
	ext, ok := f.col.Extents(id, &fontcolor.PaintOptions{PPEM: ppemOf(ppem)})
	return ext, ok && ext.Width > 0 && ext.Height < 0
}

// colorPaint is paintColor; it also returns the painter of the counting
// pass, for tests to read what the glyph cost.
func colorPaint(c gfx.Canvas, f *Font, id sfnt.GlyphID, xf gfx.Affine, ppem float64, fg gfx.Color, ext fontcolor.Extents, bounded, direct bool) (bool, *colorPainter) {
	opts := &fontcolor.PaintOptions{
		Foreground: stdcolor.NRGBA{R: fg.R, G: fg.G, B: fg.B, A: fg.A},
		PPEM:       ppemOf(ppem),
	}
	w, h := c.Size()
	root := image.Rect(0, 0, w, h)
	if cc, ok := c.(interface{ Clip() image.Rectangle }); ok {
		root = root.Intersect(cc.Clip())
	}
	tol := gfx.DefaultTolerance
	if s, ok := c.(*gfx.Surface); ok && s.Tolerance > 0 {
		tol = s.Tolerance
	}
	p := &colorPainter{f: f, dry: true, root: root, tol: tol}
	p.st = append(p.st, paintLevel{xf: xf, box: root, group: -1})
	if bounded {
		// The glyph box (y up in font units) in device pixels.
		x0, x1 := float64(ext.XBearing), float64(ext.XBearing+ext.Width)
		y0, y1 := float64(ext.YBearing+ext.Height), float64(ext.YBearing)
		g := p.hull(x0, y0, x1, y1)
		if !g.Empty() {
			g = g.Inset(-1).Intersect(root)
		}
		root = g
		p.root = root
		p.st[0].box = root
	}

	// Count.
	ok := f.col.Paint(id, p, opts)
	if !ok || p.over {
		return false, p
	}
	if !p.drew {
		return true, p
	}
	if !direct {
		// The glyph's own surface, made and then drawn onto c, which
		// is there under every group. It is costed only now that the
		// glyph is known to draw: without bounds from radlib it is the
		// whole of c's clip.
		s := area(root)
		p.charge(2 * s)
		if s+p.peak > colorMaxGroupPixels {
			p.over = true
		}
		if p.over {
			return false, p
		}
	}

	// Paint.
	q := &colorPainter{c: c, f: f, root: root, tol: tol, out: p.out, stop: p.stop, outs: p.outs}
	if direct {
		q.st = append(q.st, paintLevel{xf: xf, box: root, group: -1})
		c.Save()
		c.SetTransform(gfx.Identity)
		c.ClipRect(gfx.Rect{X: float64(root.Min.X), Y: float64(root.Min.Y), W: float64(root.Dx()), H: float64(root.Dy())})
		c.SetTransform(xf)
		ok = f.col.Paint(id, q, opts)
		q.unwind()
		c.Restore()
		return ok, p
	}
	s := gfx.NewSurface(root.Dx(), root.Dy())
	s.Tolerance = tol
	xf = xf.Then(gfx.Translate(-float64(root.Min.X), -float64(root.Min.Y)))
	s.SetTransform(xf)
	q.c = s
	q.root = image.Rect(0, 0, s.W, s.H)
	q.st = append(q.st, paintLevel{xf: xf, box: q.root, group: -1})
	ok = f.col.Paint(id, q, opts)
	q.unwind()
	c.Save()
	c.SetTransform(gfx.Identity)
	c.DrawImage(s, gfx.Rect{X: float64(root.Min.X), Y: float64(root.Min.Y), W: float64(s.W), H: float64(s.H)})
	c.Restore()
	return ok, p
}

// unwind pops what a broken font pushed and did not pop.
func (p *colorPainter) unwind() {
	for len(p.st) > 1 {
		p.pop()
	}
}

// colorEntry is a cached colour glyph: an image placed at (x, y) device
// pixels from the pen position.
type colorEntry struct {
	img   *gfx.Surface // nil when the glyph draws nothing
	x, y  int
	plain bool // over the colour budget: draw the outline instead
}

// colorGlyph rasterizes a colour glyph at device em size (k.size/64),
// with the pen at k.sub quarter pixels, or returns nil if it is too big
// to cache.
func colorGlyph(k glyphKey, fg gfx.Color) (*colorEntry, bool) {
	f := k.font
	ppem := float64(k.size) / 64
	scale := ppem / f.upem
	sub := float64(k.sub) / 4
	ext, bounded := f.colorExtents(k.id, ppem)
	var x0, y0, x1, y1 float64
	if bounded {
		x0 = math.Floor(float64(ext.XBearing)*scale+sub) - 1
		y0 = math.Floor(-float64(ext.YBearing)*scale) - 1
		x1 = math.Ceil(float64(ext.XBearing+ext.Width)*scale+sub) + 1
		y1 = math.Ceil(-float64(ext.YBearing+ext.Height)*scale) + 1
	} else {
		// No known bounds: the em box, generously.
		x0, y0 = math.Floor(-0.25*ppem), math.Floor(-1.25*ppem)
		x1, y1 = math.Ceil(1.5*ppem), math.Ceil(0.5*ppem)
	}
	w, h := x1-x0, y1-y0
	if !(w > 0 && h > 0) || w > maxColorGlyph || h > maxColorGlyph {
		return nil, false
	}
	s := gfx.NewSurface(int(w), int(h))
	xf := gfx.Affine{A: scale, D: -scale, E: sub - x0, F: -y0}
	e := &colorEntry{x: int(x0), y: int(y0)}
	if !paintColor(s, f, k.id, xf, ppem, fg, ext, bounded, true) {
		e.plain = true
		return e, true
	}
	for i := 3; i < len(s.Pix); i += 4 {
		if s.Pix[i] != 0 {
			e.img = s
			break
		}
	}
	return e, true
}
