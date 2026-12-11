package gfx

import "math"

// Resample selects the filter DrawImageResampled and Resize use to
// sample an image.
type Resample uint8

const (
	// ResampleBilinear interpolates between the four nearest source
	// pixels, as DrawImage does. It is the fastest, but when an image is
	// shrunk to less than about half its size it skips source pixels
	// and aliases (thin lines break up, fine patterns turn into moiré).
	ResampleBilinear Resample = iota

	// ResampleArea averages the source pixels under each destination
	// pixel, each weighted by how much of it the destination pixel
	// covers (a box filter over the pixel's footprint). Shrinking by a
	// whole factor gives the exact mean of each block of source pixels.
	// When enlarging, the footprint is widened to one source pixel,
	// which makes it the same as bilinear filtering. Use it to shrink
	// bitmaps such as emoji strikes and icons.
	ResampleArea

	// ResampleCatmullRom uses the Catmull-Rom cubic (Keys, a = -0.5),
	// widened by the shrink factor when shrinking. It is sharper than
	// ResampleArea and also suits enlarging, at the cost of slight
	// ringing next to hard edges, and is the slowest of the three.
	ResampleCatmullRom
)

// DrawImageResampled is DrawImage with a choice of filter. With
// ResampleBilinear (or an unknown value) it is the same as DrawImage.
// As with DrawImage, a draw that lands on whole device pixels at 1:1
// scale copies the pixels directly.
//
// The filter's footprint follows the current transform. For a rotated
// or skewed draw it is the source-space bounding box of a device pixel,
// which blurs a little more than the exact footprint would. Source
// pixels outside the image are left out of the average, so edges are not
// darkened.
//
// The work per destination pixel grows with the area of source it
// covers (up to the whole source image), so shrinking an image to a
// small fraction of its size costs about as much as reading it once.
func (s *Surface) DrawImageResampled(src *Surface, dst Rect, r Resample) {
	s.drawImage(src, dst, r)
}

// Resize returns a new w×h surface holding all of src scaled with
// filter r. It returns an empty surface when w or h is 0 and panics, as
// NewSurface does, when either is negative. A nil or empty src gives a
// transparent result.
func Resize(src *Surface, w, h int, r Resample) *Surface {
	out := NewSurface(w, h)
	if w > 0 && h > 0 {
		out.DrawImageResampled(src, Rect{W: float64(w), H: float64(h)}, r)
	}
	return out
}

// resamplePainter samples src through m (device to src pixels) with an
// area or Catmull-Rom filter.
type resamplePainter struct {
	src    *Surface
	m      Affine
	r      Resample
	fx, fy float64 // footprint of a device pixel in src pixels
	axis   bool    // m has no rotation or skew: filter separably

	// Scratch reused across spans.
	xw, yw []float32
	xi     []int32 // per span pixel: first source column
	xo     []int32 // per span pixel: offset of its weights in xw
	col    []float32
}

func newResamplePainter(src *Surface, m Affine, r Resample) *resamplePainter {
	p := &resamplePainter{src: src, m: m, r: r}
	p.axis = m.B == 0 && m.C == 0
	p.fx = math.Abs(m.A) + math.Abs(m.C)
	p.fy = math.Abs(m.B) + math.Abs(m.D)
	return p
}

// catmullRom is the Keys cubic with a = -0.5.
func catmullRom(t float64) float64 {
	t = math.Abs(t)
	switch {
	case t < 1:
		return (1.5*t-2.5)*t*t + 1
	case t < 2:
		return ((-0.5*t+2.5)*t-4)*t + 2
	}
	return 0
}

// weights appends to w the normalised filter weights for sampling an
// axis of n pixels at u (pixel centres at i+0.5) with a footprint of f
// pixels, and returns the extended slice and the first source index.
// Pixels outside [0, n) are left out; if none is left the nearest edge
// pixel gets the whole weight.
func (p *resamplePainter) weights(w []float32, u, f float64, n int) ([]float32, int) {
	s := math.Max(f, 1)
	if math.IsNaN(s) || math.IsInf(s, 0) {
		s = float64(n)
	}
	var a, b float64
	var lo, hi int
	if p.r == ResampleArea {
		a, b = u-s/2, u+s/2
		lo, hi = toInt(math.Floor(a)), toInt(math.Ceil(b))
	} else {
		lo, hi = toInt(math.Ceil(u-2*s-0.5)), toInt(math.Floor(u+2*s-0.5))+1
	}
	lo, hi = max(lo, 0), min(hi, n)
	start := len(w)
	var sum float64
	for i := lo; i < hi; i++ {
		var k float64
		if p.r == ResampleArea {
			k = math.Min(b, float64(i+1)) - math.Max(a, float64(i))
		} else {
			k = catmullRom((float64(i) + 0.5 - u) / s)
		}
		w = append(w, float32(k))
		sum += k
	}
	if !(sum > 1e-9) || math.IsInf(sum, 0) {
		w = append(w[:start], 1)
		return w, clampInt(toInt(math.Floor(u)), 0, n-1)
	}
	inv := float32(1 / sum)
	for i := start; i < len(w); i++ {
		w[i] *= inv
	}
	return w, lo
}

func (p *resamplePainter) span(s *Surface, x, y int, cov []uint8) {
	if !p.axis {
		p.span2D(s, x, y, cov)
		return
	}
	src := p.src
	cy := float64(y) + 0.5
	var y0 int
	p.yw, y0 = p.weights(p.yw[:0], p.m.D*cy+p.m.F, p.fy, src.H)

	// Horizontal taps for every pixel of the span, and the source
	// columns they reach.
	p.xw, p.xi, p.xo = p.xw[:0], p.xi[:0], p.xo[:0]
	cmin, cmax := src.W, 0
	for j := range cov {
		cx := float64(x+j) + 0.5
		o := len(p.xw)
		var x0 int
		p.xw, x0 = p.weights(p.xw, p.m.A*cx+p.m.E, p.fx, src.W)
		p.xi = append(p.xi, int32(x0))
		p.xo = append(p.xo, int32(o))
		cmin = min(cmin, x0)
		cmax = max(cmax, x0+len(p.xw)-o)
	}

	// Vertical pass: filter the columns cmin..cmax of this row.
	nc := cmax - cmin
	if cap(p.col) < nc*4 {
		p.col = make([]float32, nc*4)
	}
	col := p.col[:nc*4]
	clear(col)
	for t, wt := range p.yw {
		row := src.Pix[(y0+t)*src.Stride+cmin*4:][:nc*4]
		for i := 0; i < len(row); i += 4 {
			c := col[i : i+4 : i+4]
			r := row[i : i+4 : i+4]
			c[0] += wt * float32(r[0])
			c[1] += wt * float32(r[1])
			c[2] += wt * float32(r[2])
			c[3] += wt * float32(r[3])
		}
	}

	// Horizontal pass.
	px := s.row(x, y, len(cov))
	for j, k := range cov {
		if k == 0 {
			continue
		}
		o := int(p.xo[j])
		end := len(p.xw)
		if j+1 < len(p.xo) {
			end = int(p.xo[j+1])
		}
		c := col[(int(p.xi[j])-cmin)*4:]
		var acc [4]float32
		for t, wt := range p.xw[o:end] {
			q := c[t*4 : t*4+4 : t*4+4]
			acc[0] += wt * q[0]
			acc[1] += wt * q[1]
			acc[2] += wt * q[2]
			acc[3] += wt * q[3]
		}
		blendOver(px[j*4:j*4+4:j*4+4], toPixel(acc, k))
	}
}

// span2D filters each pixel on its own, for rotated or skewed draws.
func (p *resamplePainter) span2D(s *Surface, x, y int, cov []uint8) {
	src := p.src
	px := s.row(x, y, len(cov))
	cy := float64(y) + 0.5
	for j, k := range cov {
		if k == 0 {
			continue
		}
		cx := float64(x+j) + 0.5
		var x0, y0 int
		p.xw, x0 = p.weights(p.xw[:0], p.m.A*cx+p.m.C*cy+p.m.E, p.fx, src.W)
		p.yw, y0 = p.weights(p.yw[:0], p.m.B*cx+p.m.D*cy+p.m.F, p.fy, src.H)
		var acc [4]float32
		for t, wy := range p.yw {
			row := src.Pix[(y0+t)*src.Stride+x0*4:]
			var ra [4]float32
			for i, wx := range p.xw {
				q := row[i*4 : i*4+4 : i*4+4]
				ra[0] += wx * float32(q[0])
				ra[1] += wx * float32(q[1])
				ra[2] += wx * float32(q[2])
				ra[3] += wx * float32(q[3])
			}
			acc[0] += wy * ra[0]
			acc[1] += wy * ra[1]
			acc[2] += wy * ra[2]
			acc[3] += wy * ra[3]
		}
		blendOver(px[j*4:j*4+4:j*4+4], toPixel(acc, k))
	}
}

// toPixel rounds filtered premultiplied B, G, R, A to a valid pixel
// (alpha in [0, 255], colour no more than alpha, since Catmull-Rom can
// overshoot) scaled by coverage k.
func toPixel(acc [4]float32, k uint8) pixel {
	a := clamp8(acc[3], 255)
	c := pixel{clamp8(acc[0], a), clamp8(acc[1], a), clamp8(acc[2], a), a}
	if k != 255 {
		c = pixel{mul255(c.b, k), mul255(c.g, k), mul255(c.r, k), mul255(c.a, k)}
	}
	return c
}

func clamp8(v float32, hi uint8) uint8 {
	switch {
	case !(v > 0):
		return 0
	case v >= float32(hi):
		return hi
	}
	return uint8(v + 0.5)
}
