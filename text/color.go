package text

import (
	"bytes"
	"image"
	stdcolor "image/color"
	"image/png"
	"math"

	fontcolor "git.radon.win/radon/radlib-go/font/color"
	"git.radon.win/radon/radlib-go/font/sfnt"
	"git.radon.win/radon/radui-go/gfx"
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
// size (else the largest) and are scaled, reduced by whole factors first so that shrinking does not
// alias. fg is the colour for palette index 0xFFFF (the text colour).
//
// It reports whether it drew a colour description: false, with nothing
// drawn, when id has none (the caller then fills the outline). It also
// reports false, with nothing drawn, for a glyph that would cost more
// than a fixed budget to paint, as only a hostile font's glyphs do: more
// than 16 groups (COLR PaintComposite layers) open at once, more than
// 16 Mi pixels in open groups, or more than 64 Mi pixels filled,
// clipped and composited in all. The glyph is painted only inside its
// own bounds (as [Font.ColorGlyphBounds] gives them, plus a pixel), so
// the budget and the memory follow the glyph's size, not the canvas's.
// It paints
// straight onto c with no cache: an app that draws the same glyph often
// (a terminal's cells) paints it once onto a [gfx.Surface] and draws
// that. f may be used from many goroutines at once; c is for one
// goroutine at a time.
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
	return paintColor(c, f, id, xf, size*math.Hypot(m.A, m.B), fg)
}

// ppemOf is the bitmap strike size for an em of size pixels.
func ppemOf(size float64) int { return int(math.Ceil(min(size, 1<<20))) }

// maxColorGlyph caps the side of a cached colour glyph, in device
// pixels; bigger ones are painted straight onto the canvas.
const maxColorGlyph = 512

// Budget for painting one colour glyph, in device pixels. radlib bounds
// the paint walk (64 levels, 16384 edges) but each operation is pixel
// work here, so a 1 KB COLR table could ask for minutes of CPU and
// gigabytes of layers (radui-go #77). A glyph over budget draws nothing
// and reports false, so callers fill its outline instead. Real colour
// fonts nest a few groups and paint a few hundred layers at most; the
// work cap is 64 layers covering the whole box of a 1000 px glyph (a
// clipped fill counts its clip and its fill), and costs at most about
// 1.2 s even in blend modes. Bigger glyphs with many layers can go
// over it and fall back to their outline.
const (
	colorMaxGroups      = 16      // groups (PaintComposite layers) open at once
	colorMaxGroupPixels = 1 << 24 // pixels in open groups at once (64 MiB)
	colorMaxWork        = 1 << 26 // pixels filled, clipped and composited in all
)

// colorPainter draws a colour glyph's paint operations onto a canvas.
// Every push saves the canvas state and every pop restores it, so the
// transform, clip and group stacks nest as HarfBuzz nests them.
//
// It also counts the pixel work of each operation against the budget
// above, from the device bounds of the clip it tracks. With dry set it
// only counts, touching no canvas, so paintColor can find a glyph over
// budget before drawing any of it.
type colorPainter struct {
	c    gfx.Canvas
	f    *Font
	st   []paintLevel
	out  sfnt.Outline
	path gfx.Path
	stop []fontcolor.ColorStop

	dry    bool
	root   image.Rectangle // device pixels the glyph may paint
	groups int             // groups open
	live   int64           // pixels in open groups
	work   int64           // pixels painted so far
	over   bool            // the budget is spent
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

// charge counts n pixels of work.
func (p *colorPainter) charge(n int64) {
	p.work += n
	if p.work > colorMaxWork {
		p.over = true
	}
}

// devBox returns the device bounds of the rectangle (x0, y0)-(x1, y1)
// in the current user space, within the clip.
func (p *colorPainter) devBox(x0, y0, x1, y1 float64) image.Rectangle {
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
	).Intersect(p.box())
}

// clipTo narrows the clip bounds of the top level to r and counts the
// clip mask it costs.
func (p *colorPainter) clipTo(r image.Rectangle) {
	l := &p.st[len(p.st)-1]
	l.box = l.box.Intersect(r)
	p.charge(area(l.box))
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

// outline loads glyph g's outline into p.path, in font units, y up,
// and returns its device bounds within the clip. Once the budget is
// spent it loads nothing.
func (p *colorPainter) outline(g sfnt.GlyphID) image.Rectangle {
	p.path.Reset()
	p.out.Segments = p.out.Segments[:0]
	if p.over || p.f.sf.LoadGlyph(g, &p.out) != nil {
		return image.Rectangle{}
	}
	pt := func(q sfnt.Point) (float64, float64) { return float64(q.X), float64(q.Y) }
	open := false
	for _, s := range p.out.Segments {
		switch s.Op {
		case sfnt.MoveTo:
			if open {
				p.path.Close()
			}
			x, y := pt(s.Args[0])
			p.path.MoveTo(x, y)
			open = true
		case sfnt.LineTo:
			x, y := pt(s.Args[0])
			p.path.LineTo(x, y)
		case sfnt.QuadTo:
			cx, cy := pt(s.Args[0])
			x, y := pt(s.Args[1])
			p.path.QuadTo(cx, cy, x, y)
		case sfnt.CubicTo:
			ax, ay := pt(s.Args[0])
			bx, by := pt(s.Args[1])
			x, y := pt(s.Args[2])
			p.path.CubicTo(ax, ay, bx, by, x, y)
		}
	}
	if open {
		p.path.Close()
	}
	if p.path.Empty() {
		return image.Rectangle{}
	}
	// The control points' hull holds the curves.
	b := p.path.Bounds()
	return p.devBox(b.X, b.Y, b.X+b.W, b.Y+b.H)
}

func (p *colorPainter) PushClipGlyph(g sfnt.GlyphID) {
	p.push(gfx.Identity)
	p.clipTo(p.outline(g))
	if !p.dry {
		p.c.ClipPath(&p.path)
	}
}

func (p *colorPainter) PushClipRect(xmin, ymin, xmax, ymax float32) {
	p.push(gfx.Identity)
	p.clipTo(p.devBox(float64(xmin), float64(ymin), float64(xmax), float64(ymax)))
	if p.dry {
		return
	}
	p.path.Reset()
	p.path.Rect(gfx.Rect{X: float64(xmin), Y: float64(ymin), W: float64(xmax - xmin), H: float64(ymax - ymin)})
	p.c.ClipPath(&p.path)
}

func (p *colorPainter) PopClip() { p.pop() }

func nrgba(c stdcolor.NRGBA) gfx.Color { return gfx.Color{R: c.R, G: c.G, B: c.B, A: c.A} }

// clipRect is the whole canvas in the current user space.
func (p *colorPainter) clipRect() (gfx.Rect, bool) {
	inv, ok := p.top().Invert()
	if !ok {
		return gfx.Rect{}, false
	}
	w, h := p.c.Size()
	pts := [4]gfx.Point{inv.Apply(gfx.Pt(0, 0)), inv.Apply(gfx.Pt(float64(w), 0)), inv.Apply(gfx.Pt(0, float64(h))), inv.Apply(gfx.Pt(float64(w), float64(h)))}
	x0, y0, x1, y1 := pts[0].X, pts[0].Y, pts[0].X, pts[0].Y
	for _, q := range pts[1:] {
		x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
	}
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, true
}

// fill paints the clip. Gradients call it after building their paint,
// which is cheap next to the pixels; Color calls it with a gfx.Color.
func (p *colorPainter) fill(paint gfx.Paint) {
	p.charge(area(p.box()))
	if p.dry {
		return
	}
	if r, ok := p.clipRect(); ok {
		p.c.FillRect(r, paint)
	}
}

func (p *colorPainter) Color(c stdcolor.NRGBA, _ bool) { p.fill(nrgba(c)) }

func (p *colorPainter) FillGlyph(g sfnt.GlyphID, c stdcolor.NRGBA, _ bool) {
	p.charge(area(p.outline(g)))
	if !p.dry {
		p.c.Fill(&p.path, nrgba(c))
	}
}

// stops reads a colour line as gfx stops over [lo, hi], sorted.
func (p *colorPainter) stops(cl *fontcolor.ColorLine) (stops []gfx.Stop, lo, hi float64, spread gfx.Spread) {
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

func (p *colorPainter) LinearGradient(cl *fontcolor.ColorLine, x0, y0, x1, y1, x2, y2 float32) {
	stops, lo, hi, spread := p.stops(cl)
	if len(stops) == 0 {
		return
	}
	ax, ay, bx, by := fontcolor.ReduceLinearAnchors(x0, y0, x1, y1, x2, y2)
	a := gfx.Pt(float64(ax), float64(ay))
	b := gfx.Pt(float64(bx), float64(by))
	if hi == lo {
		p.fill(stops[len(stops)-1].Color)
		return
	}
	p.fill(gfx.LinearGradient{
		Start:  gfx.Pt(lerp(a.X, b.X, lo), lerp(a.Y, b.Y, lo)),
		End:    gfx.Pt(lerp(a.X, b.X, hi), lerp(a.Y, b.Y, hi)),
		Stops:  stops,
		Spread: spread,
		// COLR colour lines interpolate unpremultiplied, as HarfBuzz's
		// cairo painter and Skia do.
		Unpremultiplied: true,
	})
}

func (p *colorPainter) RadialGradient(cl *fontcolor.ColorLine, x0, y0, r0, x1, y1, r1 float32) {
	stops, lo, hi, spread := p.stops(cl)
	if len(stops) == 0 {
		return
	}
	c0, c1 := gfx.Pt(float64(x0), float64(y0)), gfx.Pt(float64(x1), float64(y1))
	if hi == lo {
		p.fill(stops[len(stops)-1].Color)
		return
	}
	p.fill(gfx.RadialGradient{
		C0: gfx.Pt(lerp(c0.X, c1.X, lo), lerp(c0.Y, c1.Y, lo)), R0: max(0, lerp(float64(r0), float64(r1), lo)),
		C1: gfx.Pt(lerp(c0.X, c1.X, hi), lerp(c0.Y, c1.Y, hi)), R1: max(0, lerp(float64(r0), float64(r1), hi)),
		Stops: stops, Spread: spread, Unpremultiplied: true,
	})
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
		p.fill(stops[len(stops)-1].Color)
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
	p.fill(gfx.ConicGradient{Center: gfx.Pt(float64(cx), float64(cy)), Angle: a0, Stops: out, Unpremultiplied: true})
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
	px := area(p.box())
	switch mode {
	case fontcolor.CompositeClear, fontcolor.CompositeSrc, fontcolor.CompositeSrcIn,
		fontcolor.CompositeSrcOut, fontcolor.CompositeDestIn, fontcolor.CompositeDestAtop:
		px = area(p.root)
	}
	p.st = append(p.st, paintLevel{xf: p.top(), box: p.box(), group: px})
	p.groups++
	p.live += px
	p.charge(2 * px) // made, then composited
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
	p.charge(area(p.box()))
	if p.dry {
		return true
	}
	src, err := decodePNG(img.Data)
	if err != nil {
		return true // a broken bitmap draws nothing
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
		src = reduce(src, min(k, 64))
	}
	p.push(m)
	p.c.DrawImage(src, gfx.Rect{W: float64(img.Width), H: float64(img.Height)})
	p.pop()
	return true
}

// decodePNG decodes a PNG into a premultiplied surface.
func decodePNG(b []byte) (*gfx.Surface, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	if cfg.Width > 4096 || cfg.Height > 4096 {
		return nil, image.ErrFormat
	}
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

// paintColor paints colour glyph id of f with the canvas transform
// mapping font units, y up, to device pixels. It reports whether the
// glyph had a colour description that fit the budget; when it reports
// false nothing was drawn.
//
// The paint is clipped to the glyph's bounds plus a pixel, as the
// Renderer's cache is, so groups and fills are the glyph's size and not
// the canvas's. A first pass only counts the work; the glyph is painted
// only if that fits the budget.
func paintColor(c gfx.Canvas, f *Font, id sfnt.GlyphID, xf gfx.Affine, ppem float64, fg gfx.Color) bool {
	opts := &fontcolor.PaintOptions{
		Foreground: stdcolor.NRGBA{R: fg.R, G: fg.G, B: fg.B, A: fg.A},
		PPEM:       ppemOf(ppem),
	}
	w, h := c.Size()
	root := image.Rect(0, 0, w, h)
	if cc, ok := c.(interface{ Clip() image.Rectangle }); ok {
		root = root.Intersect(cc.Clip())
	}
	p := &colorPainter{c: c, f: f, dry: true, root: root}
	p.st = append(p.st, paintLevel{xf: xf, box: root, group: -1})
	ext, bounded := f.col.Extents(id, opts)
	bounded = bounded && ext.Width > 0 && ext.Height < 0
	if bounded {
		// The glyph box (y up in font units) in device pixels.
		x0, x1 := float64(ext.XBearing), float64(ext.XBearing+ext.Width)
		y0, y1 := float64(ext.YBearing+ext.Height), float64(ext.YBearing)
		g := p.devBox(x0, y0, x1, y1)
		if !g.Empty() {
			g = g.Inset(-1).Intersect(root)
		}
		p.root = g
		p.st[0].box = g
	}

	// Count.
	ok := f.col.Paint(id, p, opts)
	if !ok || p.over {
		return false
	}

	// Paint.
	*p = colorPainter{c: c, f: f, root: p.root, st: append(p.st[:0], paintLevel{xf: xf, box: p.root, group: -1}), out: p.out, stop: p.stop}
	c.Save()
	if bounded {
		c.SetTransform(gfx.Identity)
		r := p.root
		c.ClipRect(gfx.Rect{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())})
	}
	c.SetTransform(xf)
	ok = f.col.Paint(id, p, opts)
	for len(p.st) > 1 { // unbalanced pushes from a broken font
		p.pop()
	}
	c.Restore()
	return ok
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
	ext, ok := f.col.Extents(k.id, &fontcolor.PaintOptions{PPEM: ppemOf(ppem)})
	var x0, y0, x1, y1 float64
	if ok && ext.Width > 0 && ext.Height < 0 {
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
	if !paintColor(s, f, k.id, xf, ppem, fg) {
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
