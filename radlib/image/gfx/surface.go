package gfx

import (
	"image"
	"image/color"
	"math"
	"sync/atomic"

	"git.radon.win/radon/radgo/internal/frozen"
)

// DefaultTolerance is the default maximum distance, in device pixels,
// between a curve and the line segments that approximate it.
const DefaultTolerance = 0.1

// Surface is a premultiplied B, G, R, A framebuffer plus drawing state:
// a transform and a clip rectangle, saved and restored as a stack.
//
// A Surface is not safe for concurrent use.
type Surface struct {
	// Pix holds the pixels, row by row, Stride bytes apart.
	Pix    []byte
	Stride int
	W, H   int

	// Tolerance is the curve flattening tolerance in device pixels.
	Tolerance float64

	st      state
	stack   []state
	ras     rasterizer
	mp      maskedPainter // reused by wrap
	lcdFull []uint8       // full coverage, for drawLCD
	sampled scaleScratch  // memory for scaled pictures, reused
	layer   *layer        // innermost SaveLayer target, nil for the surface
	frozen  uint64        // see Freeze; 0 without a promise
}

var freezes atomic.Uint64

func init() { frozen.Of = func(s any) uint64 { return s.(*Surface).frozen } }

// Freeze promises that nothing writes to Pix from now on. A renderer that
// has a copy of the picture on the graphics card then needn't read it each
// time it is drawn, only to find out whether it is still the same. That pays
// for pictures that are drawn in many frames: large ones, such as the
// background of a window, and many small ones, such as emoji in a text.
// Nothing else changes, and without the promise the picture is right too.
//
// Drawing on s, Set and CopyFrom end the promise by themselves: call Freeze
// again when the picture is finished. They can't know of other writes, those
// to Pix or through another Surface with the same memory. After such a write
// call Freeze before the picture is drawn, or the old one may be shown.
func (s *Surface) Freeze() { s.frozen = freezes.Add(1) }

type state struct {
	xf   Affine
	clip image.Rectangle
	cm   *clipMask // anti-aliased path clip within clip; nil for none
	fade uint8     // 255 - global alpha
	mode BlendMode
	// aliased turns off anti-aliasing of filled and stroked paths.
	aliased bool
}

// SetAntialias turns anti-aliasing of filled and stroked paths on (the
// default) or off. With it off, a pixel is painted fully when the shape
// covers at least half of it and not at all otherwise, which keeps
// thin horizontal and vertical lines crisp (SVG shape-rendering:
// crispEdges). Save and Restore keep the setting.
func (s *Surface) SetAntialias(on bool) { s.st.aliased = !on }

// NewSurface allocates a transparent w×h surface.
func NewSurface(w, h int) *Surface {
	if w < 0 || h < 0 {
		panic("gfx: negative surface size")
	}
	if w > 0 && h > math.MaxInt/4/w {
		// w*h*4 would wrap (on 32-bit platforms from 2^15 square), making
		// a tiny buffer for a huge surface.
		panic("gfx: surface too large")
	}
	return NewSurfaceFrom(make([]byte, w*h*4), w, h, w*4)
}

// NewSurfaceFrom wraps existing pixel memory, such as a shared-memory
// buffer, without copying it. pix must hold at least stride*(h-1)+w*4
// bytes in premultiplied B, G, R, A order.
func NewSurfaceFrom(pix []byte, w, h, stride int) *Surface {
	if w < 0 || h < 0 || stride < 0 || w > math.MaxInt/4 || stride < w*4 {
		panic("gfx: pixel buffer too small for surface")
	}
	// stride*(h-1)+w*4 must not wrap, or a tiny buffer would pass.
	if h > 1 && stride > (math.MaxInt-w*4)/(h-1) {
		panic("gfx: surface too large")
	}
	if h > 0 && len(pix) < stride*(h-1)+w*4 {
		panic("gfx: pixel buffer too small for surface")
	}
	s := &Surface{Pix: pix, Stride: stride, W: w, H: h, Tolerance: DefaultTolerance}
	s.st = state{xf: Identity, clip: image.Rect(0, 0, w, h)}
	return s
}

// Size returns the surface size in pixels.
func (s *Surface) Size() (w, h int) { return s.W, s.H }

// Save pushes the current transform, clip, alpha and blend mode.
func (s *Surface) Save() { s.stack = append(s.stack, s.st) }

// Restore pops the state saved by the matching Save, and composites the
// layer begun by a matching SaveLayer. Extra calls are ignored.
func (s *Surface) Restore() {
	if n := len(s.stack); n > 0 {
		if s.layer != nil && s.layer.depth == n {
			s.popLayer()
		}
		s.st = s.stack[n-1]
		s.stack = s.stack[:n-1]
	}
}

// ResetState drops every saved state and unfinished layer, and resets
// the transform to the identity, the clip to the whole surface, the
// alpha to 1 and the blend mode to SrcOver.
func (s *Surface) ResetState() {
	s.layer = nil // unfinished layers are dropped
	s.stack = s.stack[:0]
	s.st = state{xf: Identity, clip: image.Rect(0, 0, s.W, s.H)}
}

// Transform returns the current transform.
func (s *Surface) Transform() Affine { return s.st.xf }

// SetTransform replaces the current transform.
func (s *Surface) SetTransform(m Affine) { s.st.xf = m }

// Concat applies m before the current transform, so later drawing
// coordinates pass through m first.
func (s *Surface) Concat(m Affine) { s.st.xf = m.Then(s.st.xf) }

// Translate moves the origin.
func (s *Surface) Translate(x, y float64) { s.Concat(Translate(x, y)) }

// Scale scales subsequent drawing.
func (s *Surface) Scale(sx, sy float64) { s.Concat(Scale(sx, sy)) }

// Rotate rotates subsequent drawing by rad radians, clockwise on screen.
func (s *Surface) Rotate(rad float64) { s.Concat(Rotate(rad)) }

// ClipRect intersects the clip with r, given in user coordinates. The clip
// is always a device-pixel rectangle: under a rotation or skew it becomes
// the bounding box of the transformed r, and its edges round to whole
// pixels.
func (s *Surface) ClipRect(r Rect) {
	s.st.clip = s.st.clip.Intersect(s.deviceBox(r, true))
}

// ResetClip makes the clip the whole surface, or inside a layer, the
// whole layer.
func (s *Surface) ResetClip() { s.st.clip, s.st.cm = s.bounds(), nil }

// Clip returns the bounds of the current clip in device pixels. After
// ClipPath, pixels inside it may still be partly or wholly clipped.
func (s *Surface) Clip() image.Rectangle { return s.st.clip }

// deviceBox returns the device-pixel bounds of r under the current
// transform, rounding to the nearest edge or growing outwards.
func (s *Surface) deviceBox(r Rect, round bool) image.Rectangle {
	m := s.st.xf
	ps := [4]Point{m.Apply(Pt(r.X, r.Y)), m.Apply(Pt(r.X+r.W, r.Y)), m.Apply(Pt(r.X, r.Y+r.H)), m.Apply(Pt(r.X+r.W, r.Y+r.H))}
	x0, y0, x1, y1 := ps[0].X, ps[0].Y, ps[0].X, ps[0].Y
	for _, p := range ps[1:] {
		x0, y0 = math.Min(x0, p.X), math.Min(y0, p.Y)
		x1, y1 = math.Max(x1, p.X), math.Max(y1, p.Y)
	}
	if round {
		return image.Rect(toInt(math.Round(x0)), toInt(math.Round(y0)), toInt(math.Round(x1)), toInt(math.Round(y1)))
	}
	return image.Rect(toInt(math.Floor(x0)), toInt(math.Floor(y0)), toInt(math.Ceil(x1)), toInt(math.Ceil(y1)))
}

// toInt converts with saturation so huge or NaN coordinates cannot wrap.
func toInt(v float64) int {
	const lim = 1 << 30
	switch {
	case v > lim:
		return lim
	case v < -lim:
		return -lim
	case math.IsNaN(v):
		return 0
	}
	return int(v)
}

// Clear sets every pixel inside the clip to c, replacing what was there.
func (s *Surface) Clear(c Color) {
	s.fillBox(s.st.clip, c.premul(), true)
}

// fillBox fills whole device pixels, either replacing or blending.
func (s *Surface) fillBox(b image.Rectangle, c pixel, replace bool) {
	b = b.Intersect(s.st.clip)
	if b.Empty() {
		return
	}
	if replace && s.st.cm != nil {
		s.paintBox(b, replacePainter{c}, false)
		return
	}
	if !replace && (s.st.cm != nil || s.st.fade != 0 || s.st.mode != SrcOver) {
		s.compose(b, func() { s.paintBox(b, solidPainter{c}, true) })
		return
	}
	if !replace && c.a == 0 && c.r|c.g|c.b == 0 {
		return
	}
	n := b.Dx() * 4
	row0 := s.row(b.Min.X, b.Min.Y, b.Dx())
	if replace || c.a == 255 {
		for i := 0; i < n; i += 4 {
			row0[i], row0[i+1], row0[i+2], row0[i+3] = c.b, c.g, c.r, c.a
		}
		for y := b.Min.Y + 1; y < b.Max.Y; y++ {
			copy(s.row(b.Min.X, y, b.Dx()), row0)
		}
		return
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := s.row(b.Min.X, y, b.Dx())
		for i := 0; i < n; i += 4 {
			blendOver(row[i:i+4:i+4], c)
		}
	}
}

// FillRect fills r. Rectangles that land on whole device pixels take a fast
// path; others are anti-aliased like any path.
func (s *Surface) FillRect(r Rect, paint Paint) {
	if r.Empty() {
		return
	}
	if c, ok := paint.(Color); ok && s.st.xf.axisAligned() {
		m := s.st.xf
		p0, p1 := m.Apply(Pt(r.X, r.Y)), m.Apply(r.Max())
		if isInt(p0.X) && isInt(p0.Y) && isInt(p1.X) && isInt(p1.Y) {
			s.fillBox(image.Rect(toInt(p0.X), toInt(p0.Y), toInt(p1.X), toInt(p1.Y)), c.premul(), false)
			return
		}
	}
	var p Path
	s.Fill(p.Rect(r), paint)
}

func isInt(v float64) bool { return v == math.Trunc(v) }

// Fill fills the path with its fill rule.
//
// An empty path (nil, no verbs, or only moves) has no shape and draws
// nothing in any blend mode. Any other path is composed even where it
// covers no pixels or the paint is transparent, so the unbounded modes
// (Src, SrcIn, SrcOut, DstIn, DstAtop) clear the rest of the clip.
// DrawMask and DrawShadow follow the same rule.
func (s *Surface) Fill(p *Path, paint Paint) {
	if p == nil || p.Empty() {
		return
	}
	polys := p.flatten(s.st.xf, s.tol())
	s.composePolys(polys, p.Rule, paint)
}

// composePolys fills device polygons with paint under the blend mode.
func (s *Surface) composePolys(polys []polyline, rule FillRule, paint Paint) {
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	s.compose(box, func() { s.fillPolys(polys, rule, s.painterFor(paint)) })
}

func (s *Surface) tol() float64 {
	if s.Tolerance > 0 {
		return s.Tolerance
	}
	return DefaultTolerance
}

func (s *Surface) painterFor(paint Paint) painter {
	switch p := paint.(type) {
	case Color:
		return solidPainter{p.premul()}
	case nil:
		return nil
	}
	return gradientPainter(paint, s.st.xf)
}

// fillPolys rasterizes device-space polygons and paints the result.
func (s *Surface) fillPolys(polys []polyline, rule FillRule, pt painter) {
	if pt == nil {
		return
	}
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	vis := box.Intersect(s.st.clip)
	if vis.Empty() {
		return
	}
	// Rasterize the shape's whole width on the surface (not the layer,
	// whose box follows the clip) so that where the clip cuts it does not
	// change a pixel; only the clipped part's rows are stored and painted.
	// Capping at the surface bounds the cost of huge shapes.
	s.ras.reset(box.Intersect(s.Bounds()), vis)
	for _, pl := range polys {
		s.ras.addPoly(pl.pts)
	}
	s.ras.render(s, rule, s.wrap(pt))
}

// polyBounds returns the device-pixel box around the polygons.
func polyBounds(polys []polyline) (image.Rectangle, bool) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	any := false
	for _, pl := range polys {
		if len(pl.pts) < 2 {
			continue
		}
		for _, q := range pl.pts {
			x0, y0 = math.Min(x0, q.X), math.Min(y0, q.Y)
			x1, y1 = math.Max(x1, q.X), math.Max(y1, q.Y)
		}
		any = true
	}
	if !any {
		return image.Rectangle{}, false
	}
	return image.Rect(toInt(math.Floor(x0)), toInt(math.Floor(y0)), toInt(math.Ceil(x1)), toInt(math.Ceil(y1))), true
}

// ColorModel implements image.Image.
func (s *Surface) ColorModel() color.Model { return color.RGBAModel }

// Bounds implements image.Image.
func (s *Surface) Bounds() image.Rectangle { return image.Rect(0, 0, s.W, s.H) }

// At implements image.Image, returning a premultiplied color.RGBA.
func (s *Surface) At(x, y int) color.Color {
	if x < 0 || y < 0 || x >= s.W || y >= s.H {
		return color.RGBA{}
	}
	i := y*s.Stride + x*4
	return color.RGBA{s.Pix[i+2], s.Pix[i+1], s.Pix[i], s.Pix[i+3]}
}

// Set implements draw.Image. It replaces the pixel and ignores the clip.
func (s *Surface) Set(x, y int, c color.Color) {
	if x < 0 || y < 0 || x >= s.W || y >= s.H {
		return
	}
	p := fromStd(c)
	if s.frozen != 0 {
		s.frozen = 0
	}
	i := y*s.Stride + x*4
	s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3] = p.b, p.g, p.r, p.a
}

// Pixel returns the straight-alpha color at (x, y).
func (s *Surface) Pixel(x, y int) Color {
	if x < 0 || y < 0 || x >= s.W || y >= s.H {
		return Color{}
	}
	i := y*s.Stride + x*4
	return pixel{s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3]}.toColor()
}

// FromImage copies any image into a new surface.
func FromImage(img image.Image) *Surface {
	b := img.Bounds()
	s := NewSurface(b.Dx(), b.Dy())
	if n, ok := img.(*image.NRGBA); ok {
		for y := range s.H {
			from, to := n.Pix[y*n.Stride:][:s.W*4], s.Pix[y*s.Stride:][:s.W*4]
			for i := 0; i+4 <= len(from) && i+4 <= len(to); i += 4 {
				c, d := from[i:i+4:i+4], to[i:i+4:i+4]
				if a := uint32(c[3]); a != 0 { // as color.NRGBA.RGBA does it
					a *= 0x101
					d[0] = uint8(uint32(c[2]) * a / 0xff >> 8)
					d[1] = uint8(uint32(c[1]) * a / 0xff >> 8)
					d[2] = uint8(uint32(c[0]) * a / 0xff >> 8)
					d[3] = c[3]
				}
			}
		}
		return s
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			s.Set(x-b.Min.X, y-b.Min.Y, img.At(x, y))
		}
	}
	return s
}

// CopyFrom copies the w×h pixels at (sx, sy) of src to (dx, dy) of s,
// clipped to both surfaces and ignoring transform, clip and blending.
// src may be s itself, with overlapping rectangles, as when scrolling.
func (s *Surface) CopyFrom(src *Surface, sx, sy, w, h, dx, dy int) {
	// Clip the source, then the destination, moving both together.
	if sx < 0 {
		w, dx, sx = w+sx, dx-sx, 0
	}
	if sy < 0 {
		h, dy, sy = h+sy, dy-sy, 0
	}
	if dx < 0 {
		w, sx, dx = w+dx, sx-dx, 0
	}
	if dy < 0 {
		h, sy, dy = h+dy, sy-dy, 0
	}
	w = min(w, src.W-sx, s.W-dx)
	h = min(h, src.H-sy, s.H-dy)
	if w <= 0 || h <= 0 {
		return
	}
	if s.frozen != 0 {
		s.frozen = 0
	}
	n := w * 4
	if src == s && dy > sy {
		// Moving down within one surface: copy bottom rows first.
		for y := h - 1; y >= 0; y-- {
			copy(s.Pix[(dy+y)*s.Stride+dx*4:][:n], src.Pix[(sy+y)*src.Stride+sx*4:][:n])
		}
		return
	}
	for y := 0; y < h; y++ {
		copy(s.Pix[(dy+y)*s.Stride+dx*4:][:n], src.Pix[(sy+y)*src.Stride+sx*4:][:n])
	}
}
