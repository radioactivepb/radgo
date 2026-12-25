package gfx

import (
	"encoding/binary"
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

	// LCD means Pix holds three coverages per pixel, for its red, green
	// and blue, and Stride is at least 3*W: text antialiased at the
	// screen's subpixels. DrawMask blends each channel by its own
	// coverage where the surface is opaque, and by the mean of the three
	// elsewhere, as it does for paints that are not a Color and in blend
	// modes other than SrcOver. Canvases other than a Surface may not
	// know LCD masks.
	LCD bool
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
// clip: the mask covers only the part of the path's pixels inside clip.
// A path far larger than 16384 pixels is fine as long as its part inside
// clip is not. It returns nil when the path covers nothing in clip, or
// when that part is wider or taller than 16384 pixels.
//
// Pixels inside clip do not depend on clip (as Surface drawing does not
// depend on its clip): for a path RasterizeMask accepts (16384 pixels or
// less each way), the mask is exactly RasterizeMask's cut to clip, so
// masks for clips that overlap agree bit for bit where they overlap.
// Getting this costs work and scratch memory in proportion to the path's
// width times clip's height. A larger path, which RasterizeMask refuses,
// is computed as Fill computes it on a surface whose bounds are clip:
// memory and work follow clip, and pixels for different clips can differ
// by float rounding (one coverage level).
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
	// frame is the extent coverage is computed over and vis the part
	// stored. Coverage inside vis is the same for any vis within frame
	// (see rasterizer), so a frame that does not depend on clip makes the
	// mask clip-invariant: the path's pixel bounds, RasterizeMask's frame.
	// A path past the size limit has no RasterizeMask to agree with, and
	// its bounds would cost memory in proportion to its width, so it is
	// framed by clip (as Fill frames it on a surface whose bounds are
	// clip).
	frame := image.Rect(toInt(math.Floor(x0)), toInt(math.Floor(y0)), toInt(math.Ceil(x1)), toInt(math.Ceil(y1)))
	fits := x1-x0 <= 1<<14 && y1-y0 <= 1<<14
	box := frame
	if clip != nil {
		box = frame.Intersect(*clip)
		if box.Empty() {
			return nil
		}
		if !fits {
			frame = box
			// The size limit applies to the part inside clip, measured
			// as RasterizeMask measures the whole path.
			cx0, cy0 := math.Max(x0, float64(clip.Min.X)), math.Max(y0, float64(clip.Min.Y))
			cx1, cy1 := math.Min(x1, float64(clip.Max.X)), math.Min(y1, float64(clip.Max.Y))
			fits = cx1-cx0 <= 1<<14 && cy1-cy0 <= 1<<14
		}
	}
	if !fits {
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
		clear(pix) // render writes only the covered spans of each row
	}
	*dst = Mask{Pix: pix, Stride: box.Dx(), W: box.Dx(), H: box.Dy(), X: box.Min.X, Y: box.Min.Y}
	z.r.reset(frame, box)
	for _, pl := range z.polys {
		z.r.addPoly(pl.pts)
	}
	z.r.render(nil, p.Rule, maskPainter{dst})
	return dst
}

// Runs rasterizes a fill of p as a Surface does, but calls f with the
// coverage as it is found instead of painting it. It is for canvases that
// paint elsewhere, such as on a GPU, and treat the inside of a shape and
// its edges differently.
//
// m, tol and p's fill rule are as in RasterizeMask. bounds are the pixels
// of the whole target and clip the part to paint, such as the damaged
// area. The coverages are exactly those with which a Surface that has
// these bounds fills p under this clip rectangle, so a pixel does not
// depend on clip. Under other bounds, and from RasterizeClip, it can
// differ by float rounding when p reaches out of them: by a level, or more
// for coordinates in the trillions. Without antialiasing a
// Surface fills the pixels with a coverage of 128 or more. There is no
// limit on the size of p; scratch memory grows with the width of its part
// inside bounds times the height of its part inside clip.
//
// Each call of f describes the pixels x0 to x1-1 of row y. A nil cov means
// that p covers all of them fully; otherwise cov holds the coverage of
// each, from 1 to 254. Runs are as long as they can be and come top to
// bottom and left to right; pixels without coverage are left out. cov is
// valid only until f returns, and f must neither change it nor use z.
//
// The result is false if p has no line at all, not even outside of clip,
// such as a path of moves. A Surface then paints nothing, also in the blend
// modes that clear what a shape doesn't cover. A path with lines but no
// area, such as a single straight one, gives true, though f is not called.
//
// Runs allocates nothing once z's buffers have grown.
//
// Experimental: made for gfx/gpu, and may change with it.
func (z *Rasterizer) Runs(p *Path, m Affine, tol float64, bounds, clip image.Rectangle, f func(y, x0, x1 int, cov []uint8)) bool {
	if p == nil || p.Empty() {
		return false
	}
	if !(tol > 0) { // NaN too, as in Surface.tol
		tol = DefaultTolerance
	}
	z.polys = p.flattenInto(z.polys, m, tol)
	return z.r.runs(z.polys, p.Rule, bounds, clip, f)
}

// PathBounds returns the device pixels around p under m, flattened as
// Runs does it: the box that Surface.BackdropFilter works on. It is false
// for a path with no lines.
//
// Experimental: made for gfx/gpu, and may change with it.
func (z *Rasterizer) PathBounds(p *Path, m Affine, tol float64) (image.Rectangle, bool) {
	if p == nil || p.Empty() {
		return image.Rectangle{}, false
	}
	if !(tol > 0) { // NaN too, as in Surface.tol
		tol = DefaultTolerance
	}
	z.polys = p.flattenInto(z.polys, m, tol)
	return polyBounds(z.polys)
}

// StrokeRuns is Runs for the outline that Surface.Stroke paints along p
// with style st. Unlike Runs it allocates, to build the outline.
//
// Experimental: made for gfx/gpu, and may change with it.
func (z *Rasterizer) StrokeRuns(p *Path, st StrokeStyle, m Affine, tol float64, bounds, clip image.Rectangle, f func(y, x0, x1 int, cov []uint8)) bool {
	if p == nil || p.Empty() {
		return false
	}
	if !(tol > 0) { // NaN too, as in Surface.tol
		tol = DefaultTolerance
	}
	return z.r.runs(strokeOutline(p, st, m, tol), NonZero, bounds, clip, f)
}

// runs rasterizes device polygons in the frame Surface.fillPolys uses. It
// reports whether there are any.
func (r *rasterizer) runs(polys []polyline, rule FillRule, bounds, clip image.Rectangle, f func(y, x0, x1 int, cov []uint8)) bool {
	box, ok := polyBounds(polys)
	if !ok {
		return false
	}
	frame := box.Intersect(bounds)
	vis := frame.Intersect(clip)
	if vis.Empty() {
		return true
	}
	r.reset(frame, vis)
	for _, pl := range polys {
		r.addPoly(pl.pts)
	}
	r.render(nil, rule, runPainter{f})
	return true
}

// runPainter hands coverage to a function as runs (see Rasterizer.Runs).
type runPainter struct {
	f func(y, x0, x1 int, cov []uint8)
}

func (p runPainter) span(_ *Surface, x, y int, cov []uint8) {
	for i := 0; i < len(cov); {
		j := i + 1
		switch cov[i] {
		case 0:
			for j < len(cov) && cov[j] == 0 {
				j++
			}
		case 255:
			for j+8 <= len(cov) && binary.LittleEndian.Uint64(cov[j:]) == math.MaxUint64 {
				j += 8
			}
			for j < len(cov) && cov[j] == 255 {
				j++
			}
			p.f(y, x+i, x+j, nil)
		default:
			for j < len(cov) && cov[j] != 0 && cov[j] != 255 {
				j++
			}
			p.f(y, x+i, x+j, cov[i:j:j])
		}
		i = j
	}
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
	if m.LCD {
		s.drawLCD(m, x, y, paint)
		return
	}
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
