package gfx

import (
	"image"
	"math"
)

// Mask is an 8-bit coverage image, such as a rasterized glyph. Pixel (i, j)
// of the mask sits at device offset (X+i, Y+j) from the point it is drawn
// at, so X and Y place the mask relative to its origin (for a glyph, the
// pen position on the baseline).
type Mask struct {
	Pix    []uint8
	Stride int
	W, H   int
	X, Y   int
}

// RasterizeMask fills p, transformed by m, into a mask that covers exactly
// the pixels it touches. The path's coordinates after m are device pixels
// relative to the mask origin. tol is the curve flattening tolerance in
// pixels (0 means DefaultTolerance). It returns nil when nothing is
// covered, or when the path is wider or taller than 16384 pixels; use
// RasterizeMaskClip when only part of a large path is needed.
//
// Each call allocates a new mask and scratch buffers; a Rasterizer
// reuses them.
func RasterizeMask(p *Path, m Affine, tol float64) *Mask {
	var z Rasterizer
	return z.rasterize(nil, p, m, tol, nil)
}

// RasterizeMaskClip is RasterizeMask limited to the device pixels in
// clip: the mask covers only the part of the path's pixels inside clip,
// so its memory and the work to fill it are bounded by clip's size, not
// the path's. A path far larger than 16384 pixels is fine as long as its
// part inside clip is not. It returns nil when the path covers nothing in
// clip, or when that part is wider or taller than 16384 pixels.
//
// The clip acts like the bounds of a Surface: coverage is computed as
// Fill computes it on a surface whose bounds are clip. When the path lies
// inside clip the mask is exactly RasterizeMask's. When clip cuts it,
// pixels inside clip can differ from RasterizeMask's by float rounding
// (one coverage level at most in practice), because the edges left of
// clip are summed at its edge rather than where they lie.
func RasterizeMaskClip(p *Path, m Affine, tol float64, clip image.Rectangle) *Mask {
	var z Rasterizer
	return z.rasterize(nil, p, m, tol, &clip)
}

// A Rasterizer fills paths into masks like RasterizeMask and
// RasterizeMaskClip, but keeps its scratch buffers (flattened points, the
// coverage accumulator) between calls and can write into a caller's
// mask, so rasterizing many glyphs or shapes allocates only when one
// needs more room than any before it.
//
// The zero value is ready to use. A Rasterizer is not safe for
// concurrent use; give each goroutine its own. Its buffers grow to fit
// the largest mask it has made and are freed with it.
type Rasterizer struct {
	r     rasterizer
	polys []polyline
}

// Rasterize is RasterizeMask writing into dst. dst's Pix is reused when
// it has the capacity (its old contents are overwritten) and its fields
// are set to describe the new mask, which is returned; a nil dst means
// allocate a new Mask. When nothing is covered it returns nil and leaves
// dst (if not nil) with no width or height, keeping Pix's capacity for
// the next call. The mask shares dst's Pix, so to keep one mask while
// rasterizing the next, pass a different dst (or nil).
func (z *Rasterizer) Rasterize(dst *Mask, p *Path, m Affine, tol float64) *Mask {
	return z.rasterize(dst, p, m, tol, nil)
}

// RasterizeClip is RasterizeMaskClip writing into dst, reusing dst and
// the Rasterizer's buffers as Rasterize does.
func (z *Rasterizer) RasterizeClip(dst *Mask, p *Path, m Affine, tol float64, clip image.Rectangle) *Mask {
	return z.rasterize(dst, p, m, tol, &clip)
}

// rasterize does the work for every RasterizeMask form; a nil clip means
// none.
func (z *Rasterizer) rasterize(dst *Mask, p *Path, m Affine, tol float64, clip *image.Rectangle) *Mask {
	if dst != nil {
		*dst = Mask{Pix: dst.Pix[:0]}
	}
	if p == nil || p.Empty() {
		return nil
	}
	if tol <= 0 {
		tol = DefaultTolerance
	}
	z.polys = p.flattenInto(z.polys, m, tol)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, pl := range z.polys {
		if len(pl.pts) < 2 {
			continue
		}
		for _, q := range pl.pts {
			if !finite(q) {
				continue
			}
			x0, y0 = math.Min(x0, q.X), math.Min(y0, q.Y)
			x1, y1 = math.Max(x1, q.X), math.Max(y1, q.Y)
		}
	}
	if !(x0 < x1 && y0 < y1) {
		return nil
	}
	// The frame is the path's pixel bounds, cut to clip: exactly
	// RasterizeMask's when the path lies inside clip, and the frame Fill
	// uses on a surface whose bounds are clip otherwise.
	box := image.Rect(toInt(math.Floor(x0)), toInt(math.Floor(y0)), toInt(math.Ceil(x1)), toInt(math.Ceil(y1)))
	if clip != nil {
		box = box.Intersect(*clip)
		if box.Empty() {
			return nil
		}
		// The size limit applies to the part inside clip, measured as
		// RasterizeMask measures the whole path.
		x0, y0 = math.Max(x0, float64(clip.Min.X)), math.Max(y0, float64(clip.Min.Y))
		x1, y1 = math.Min(x1, float64(clip.Max.X)), math.Min(y1, float64(clip.Max.Y))
	}
	if x1-x0 > 1<<14 || y1-y0 > 1<<14 {
		return nil
	}
	if dst == nil {
		dst = new(Mask)
	}
	n := box.Dx() * box.Dy()
	pix := dst.Pix[:0]
	if cap(pix) < n {
		pix = make([]uint8, n)
	} else {
		pix = pix[:n]
		clear(pix) // render writes only the inked run of each row
	}
	*dst = Mask{Pix: pix, Stride: box.Dx(), W: box.Dx(), H: box.Dy(), X: box.Min.X, Y: box.Min.Y}
	z.r.reset(box, box)
	for _, pl := range z.polys {
		z.r.addPoly(pl.pts)
	}
	z.r.render(nil, p.Rule, maskPainter{dst})
	return dst
}

// maskPainter stores coverage into a mask.
type maskPainter struct{ m *Mask }

func (p maskPainter) span(_ *Surface, x, y int, cov []uint8) {
	i := (y-p.m.Y)*p.m.Stride + x - p.m.X
	copy(p.m.Pix[i:i+len(cov)], cov)
}

// DrawMask paints paint through mask m with its origin at device pixel
// (x, y). The current transform is ignored (callers rasterize masks at
// device resolution); the clip applies.
//
// A nil mask, or one with no width or no height, has no shape and draws
// nothing in any blend mode, as Fill does for an empty path. Any other
// mask is composed even where its coverage is zero or it lies outside
// the clip, so the unbounded modes (Src, SrcIn, SrcOut, DstIn, DstAtop)
// clear the rest of the clip.
func (s *Surface) DrawMask(m *Mask, x, y int, paint Paint) {
	if m == nil || m.W <= 0 || m.H <= 0 {
		return
	}
	box, ok := maskBox(m, x, y)
	if !ok {
		s.composeNothing() // too far out to touch the surface
		return
	}
	s.compose(box, func() { s.drawMask(m, x, y, paint) })
}

// maskBox returns the device pixels m covers when drawn at (x, y). The sum
// is made in 64 bits: x+m.X wraps for offsets near the int limits on
// 32-bit platforms (and the wrapped box indexed the mask out of range). It
// reports false when the mask lies too far out to touch any surface.
func maskBox(m *Mask, x, y int) (image.Rectangle, bool) {
	const lim = 1 << 30
	x0, y0 := int64(x)+int64(m.X), int64(y)+int64(m.Y)
	x1, y1 := min(x0+int64(m.W), lim), min(y0+int64(m.H), lim)
	if x0 < -lim || y0 < -lim || x0 >= lim || y0 >= lim || x1 <= x0 || y1 <= y0 {
		return image.Rectangle{}, false
	}
	return image.Rect(int(x0), int(y0), int(x1), int(y1)), true
}

func (s *Surface) drawMask(m *Mask, x, y int, paint Paint) {
	pt := s.wrap(s.painterFor(paint))
	if pt == nil {
		return
	}
	box, ok := maskBox(m, x, y)
	if !ok {
		return
	}
	dst := box.Intersect(s.st.clip)
	if dst.Empty() {
		return
	}
	ox, oy := box.Min.X, box.Min.Y
	for py := dst.Min.Y; py < dst.Max.Y; py++ {
		row := m.Pix[(py-oy)*m.Stride:]
		cov := row[dst.Min.X-ox : dst.Max.X-ox]
		// Trim empty ends so the painter sees only the inked run.
		a, b := 0, len(cov)
		for a < b && cov[a] == 0 {
			a++
		}
		for b > a && cov[b-1] == 0 {
			b--
		}
		if a < b {
			pt.span(s, dst.Min.X+a, py, cov[a:b])
		}
	}
}
