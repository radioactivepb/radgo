package gfx

import (
	"image"
	"math"
)

// MaxBlurSigma caps the standard deviation of blurs and shadows, in
// device pixels, so a hostile radius cannot demand huge buffers.
const MaxBlurSigma = 256

// blurPlan follows the Filter Effects spec for feGaussianBlur: from
// σ = 2 up, three box blurs approximate the Gaussian; below that, a
// true Gaussian kernel. pad is how far the result spreads.
type blurPlan struct {
	boxes  [3][2]int // left and right extents of each box
	kernel []float32 // for small σ: weights from -radius to radius
	pad    int
}

func planBlur(sigma float64) (blurPlan, bool) {
	if !(sigma > 0) {
		return blurPlan{}, false
	}
	sigma = min(sigma, MaxBlurSigma)
	var p blurPlan
	if sigma < 2 {
		r := int(math.Ceil(3 * sigma))
		p.kernel = make([]float32, 2*r+1)
		sum := 0.0
		for i := -r; i <= r; i++ {
			w := math.Exp(-float64(i*i) / (2 * sigma * sigma))
			p.kernel[i+r] = float32(w)
			sum += w
		}
		for i := range p.kernel {
			p.kernel[i] /= float32(sum)
		}
		p.pad = r
		return p, true
	}
	d := int(math.Floor(sigma*3*math.Sqrt(2*math.Pi)/4 + 0.5))
	if d%2 == 1 {
		h := (d - 1) / 2
		p.boxes = [3][2]int{{h, h}, {h, h}, {h, h}}
		p.pad = 3 * h
	} else {
		h := d / 2
		p.boxes = [3][2]int{{h, h - 1}, {h - 1, h}, {h, h}}
		p.pad = 3 * h
	}
	return p, true
}

// line blurs n samples in a (in place, using b as scratch), treating
// samples outside as zero.
func (p *blurPlan) line(a, b []float32) {
	n := len(a)
	if p.kernel != nil {
		r := len(p.kernel) / 2
		for i := 0; i < n; i++ {
			var s float32
			for k := max(0, i-r); k <= min(n-1, i+r); k++ {
				s += a[k] * p.kernel[k-i+r]
			}
			b[i] = s
		}
		copy(a, b)
		return
	}
	for _, bx := range p.boxes {
		l, r := bx[0], bx[1]
		inv := 1 / float32(l+r+1)
		// Window [i-l, i+r]; start with [−l, r].
		var s float32
		for k := 0; k <= min(n-1, r); k++ {
			s += a[k]
		}
		for i := 0; i < n; i++ {
			b[i] = s * inv
			if k := i + r + 1; k < n {
				s += a[k]
			}
			if k := i - l; k >= 0 {
				s -= a[k]
			}
		}
		a, b = b, a
	}
	// Three passes leave the result in the scratch buffer.
	copy(b, a)
}

// blurPlane blurs a w×h plane of nch interleaved 8-bit channels, rows
// stride bytes apart, in place.
func (p *blurPlan) plane(pix []byte, w, h, stride, nch int) {
	n := max(w, h)
	a, b := make([]float32, n), make([]float32, n)
	for c := 0; c < nch; c++ {
		for y := 0; y < h; y++ {
			row := pix[y*stride:]
			nonzero := false
			for x := 0; x < w; x++ {
				a[x] = float32(row[x*nch+c])
				nonzero = nonzero || a[x] != 0
			}
			if !nonzero {
				continue
			}
			p.line(a[:w], b[:w])
			for x := 0; x < w; x++ {
				row[x*nch+c] = uint8(min(255, b[x]+0.5))
			}
		}
		for x := 0; x < w; x++ {
			nonzero := false
			for y := 0; y < h; y++ {
				a[y] = float32(pix[y*stride+x*nch+c])
				nonzero = nonzero || a[y] != 0
			}
			if !nonzero {
				continue
			}
			p.line(a[:h], b[:h])
			for y := 0; y < h; y++ {
				pix[y*stride+x*nch+c] = uint8(min(255, b[y]+0.5))
			}
		}
	}
	if nch == 4 {
		// Rounding must not leave a colour above its alpha.
		for y := 0; y < h; y++ {
			row := pix[y*stride : y*stride+w*4]
			for i := 0; i < len(row); i += 4 {
				a := row[i+3]
				row[i], row[i+1], row[i+2] = min(row[i], a), min(row[i+1], a), min(row[i+2], a)
			}
		}
	}
}

// BlurMask returns m blurred with a Gaussian of standard deviation sigma
// (in pixels), grown to hold the spread. It returns m itself when sigma
// is not positive.
func BlurMask(m *Mask, sigma float64) *Mask {
	p, ok := planBlur(sigma)
	if m == nil || !ok {
		return m
	}
	out := &Mask{W: m.W + 2*p.pad, H: m.H + 2*p.pad, X: m.X - p.pad, Y: m.Y - p.pad}
	out.Stride = out.W
	out.Pix = make([]uint8, out.W*out.H)
	for y := 0; y < m.H; y++ {
		copy(out.Pix[(y+p.pad)*out.Stride+p.pad:], m.Pix[y*m.Stride:y*m.Stride+m.W])
	}
	p.plane(out.Pix, out.W, out.H, out.Stride, 1)
	return out
}

// Blur blurs the pixels inside r (device pixels, within the clip) with a
// Gaussian of standard deviation sigma, as CSS's blur() filter does;
// pixels outside r count as transparent. The transform, path clip,
// alpha and blend mode do not apply.
func (s *Surface) Blur(r image.Rectangle, sigma float64) {
	p, ok := planBlur(sigma)
	r = r.Intersect(s.st.clip)
	if !ok || r.Empty() {
		return
	}
	w, h := r.Dx(), r.Dy()
	buf := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		copy(buf[y*w*4:], s.row(r.Min.X, r.Min.Y+y, w))
	}
	p.plane(buf, w, h, w*4, 4)
	for y := 0; y < h; y++ {
		copy(s.row(r.Min.X, r.Min.Y+y, w), buf[y*w*4:])
	}
}

// DrawShadow paints the blurred shadow of p, filled under the current
// transform, offset by offset device pixels, as the HTML canvas does for
// shadowBlur (σ = blur/2, in device pixels) and shadowOffset. The clip,
// alpha and blend mode apply.
func (s *Surface) DrawShadow(p *Path, offset Point, blur float64, c Color) {
	if p == nil || p.Empty() || c.A == 0 || !finite(offset) {
		return
	}
	plan, _ := planBlur(blur / 2)
	ox, oy := toInt(math.Round(offset.X)), toInt(math.Round(offset.Y))
	polys := p.flatten(s.st.xf, s.tol())
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	// Only shape within reach of the visible part matters.
	visible := s.st.clip.Sub(image.Pt(ox, oy))
	box = box.Intersect(visible.Inset(-plan.pad))
	if box.Empty() {
		return
	}
	m := &Mask{W: box.Dx(), H: box.Dy(), Stride: box.Dx(), X: box.Min.X, Y: box.Min.Y}
	m.Pix = make([]uint8, m.W*m.H)
	var r rasterizer
	r.reset(box)
	for _, pl := range polys {
		r.addPoly(pl.pts)
	}
	r.render(nil, p.Rule, maskPainter{m})
	if blur > 0 {
		m = BlurMask(m, blur/2)
	}
	s.DrawMask(m, ox, oy, c)
}
