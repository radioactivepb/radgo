// Package blur is the box and Gaussian blur core shared by gfx,
// gfx/filtergraph and radui's GPU canvas: plans that approximate a
// Gaussian with three box blurs (or a true kernel for small σ), passes
// over 8-bit planes, and the same blurs as kernels for a graphics card.
package blur

import "math"

// MaxSigma caps the standard deviation of a plan, in pixels. It equals
// gfx.MaxBlurSigma.
const MaxSigma = 256

// Plan follows the Filter Effects spec for feGaussianBlur: from
// σ = 2 up, three box blurs approximate the Gaussian; below that, a
// true Gaussian kernel. Pad is how far the result spreads.
type Plan struct {
	Boxes  [3][2]int // left and right extents of each box
	Kernel []float32 // for small σ: weights from -radius to radius
	Pad    int
}

// New plans a blur of standard deviation sigma pixels, capped at
// MaxSigma; ok is false when sigma is not positive, or so small that its
// square is zero.
func New(sigma float64) (Plan, bool) {
	if !(sigma > 0 && sigma*sigma > 0) { // the weights would be 0/0
		return Plan{}, false
	}
	sigma = min(sigma, MaxSigma)
	var p Plan
	if sigma < 2 {
		r := int(math.Ceil(3 * sigma))
		p.Kernel = make([]float32, 2*r+1)
		sum := 0.0
		for i := -r; i <= r; i++ {
			w := math.Exp(-float64(i*i) / (2 * sigma * sigma))
			p.Kernel[i+r] = float32(w)
			sum += w
		}
		for i := range p.Kernel {
			p.Kernel[i] /= float32(sum)
		}
		p.Pad = r
		return p, true
	}
	return Box(int(math.Floor(sigma*3*math.Sqrt(2*math.Pi)/4 + 0.5))), true
}

// BoxVar is the variance of the three boxes Box(d) makes.
func BoxVar(d int) float64 {
	if d%2 == 1 {
		return float64(d*d-1) / 4
	}
	return float64(3*d*d+2*d-2) / 12
}

// Box is three boxes of total width about 3d, as feGaussianBlur
// specifies.
func Box(d int) Plan {
	var p Plan
	if d%2 == 1 {
		h := (d - 1) / 2
		p.Boxes = [3][2]int{{h, h}, {h, h}, {h, h}}
		p.Pad = 3 * h
	} else {
		h := d / 2
		p.Boxes = [3][2]int{{h, h - 1}, {h - 1, h}, {h, h}}
		p.Pad = 3 * h
	}
	return p
}

// Line blurs n samples in a (in place, using b and, for box blurs, t of
// at least 2n as scratch), treating samples outside as zero. Kernel
// plans do not use t; callers pass nil.
//
// Box blurs keep unnormalised sums, which are whole numbers and exact in
// float64, and divide once at the end: running sums of rounded averages
// would make a sample's result depend on where the line starts, so a
// shadow cut by a clip would come out a level off its unclipped self.
func (p *Plan) Line(a, b []float32, t []float64) {
	n := len(a)
	if p.Kernel != nil {
		r := len(p.Kernel) / 2
		for i := 0; i < n; i++ {
			var s float32
			for k := max(0, i-r); k <= min(n-1, i+r); k++ {
				s += a[k] * p.Kernel[k-i+r]
			}
			b[i] = s
		}
		copy(a, b)
		return
	}
	if len(t) < 2*n {
		panic("blur: scratch shorter than 2n")
	}
	x, y := t[:n], t[n:2*n]
	for i, v := range a {
		x[i] = float64(v)
	}
	div := 1.0
	for _, bx := range p.Boxes {
		l, r := bx[0], bx[1]
		div *= float64(l + r + 1)
		// Window [i-l, i+r]; start with [−l, r].
		var s float64
		for k := 0; k <= min(n-1, r); k++ {
			s += x[k]
		}
		for i := 0; i < n; i++ {
			y[i] = s
			if k := i + r + 1; k < n {
				s += x[k]
			}
			if k := i - l; k >= 0 {
				s -= x[k]
			}
		}
		x, y = y, x
	}
	for i, v := range x {
		b[i] = float32(v / div)
	}
}

// Plane blurs a w×h plane of nch interleaved 8-bit channels, rows
// stride bytes apart, in place.
func (p *Plan) Plane(pix []byte, w, h, stride, nch int) {
	if nch == 4 && p.Kernel == nil {
		p.Plane4(pix, w, h, stride)
		return
	}
	n := max(w, h)
	a, b := make([]float32, n), make([]float32, n)
	var t []float64
	if p.Kernel == nil {
		t = make([]float64, 2*n)
	}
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
			p.Line(a[:w], b[:w], t)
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
			p.Line(a[:h], b[:h], t)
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

// Line4 box-blurs n pixels of four interleaved channels with float sums (in place, using b as scratch).
func (p *Plan) Line4(a, b []float32) {
	n := len(a) / 4
	for _, bx := range p.Boxes {
		l, r := bx[0], bx[1]
		inv := 1 / float32(l+r+1)
		var s0, s1, s2, s3 float32
		for k := 0; k <= min(n-1, r); k++ {
			q := a[k*4 : k*4+4 : k*4+4]
			s0, s1, s2, s3 = s0+q[0], s1+q[1], s2+q[2], s3+q[3]
		}
		for i := 0; i < n; i++ {
			o := b[i*4 : i*4+4 : i*4+4]
			o[0] = s0 * inv
			o[1] = s1 * inv
			o[2] = s2 * inv
			o[3] = s3 * inv
			if k := i + r + 1; k < n {
				q := a[k*4 : k*4+4 : k*4+4]
				s0, s1, s2, s3 = s0+q[0], s1+q[1], s2+q[2], s3+q[3]
			}
			if k := i - l; k >= 0 {
				q := a[k*4 : k*4+4 : k*4+4]
				s0, s1, s2, s3 = s0-q[0], s1-q[1], s2-q[2], s3-q[3]
			}
		}
		a, b = b, a
	}
	copy(b, a)
}

// Plane4 blurs premultiplied four-channel pixels, all channels at once,
// in floats.
func (p *Plan) Plane4(pix []byte, w, h, stride int) {
	p.rows4(pix, w, h, stride)
	p.cols4(pix, w, h, stride)
	capColour(pix, w, h, stride)
}

// boxes lists the box passes: none for a kernel plan.
func (p *Plan) boxes() [][2]int {
	if p.Kernel != nil {
		return nil
	}
	return p.Boxes[:]
}

// line4 is Line4 for either kind of plan.
func (p *Plan) line4(a, b []float32) {
	if p.Kernel == nil {
		p.Line4(a, b)
		return
	}
	n, r := len(a)/4, len(p.Kernel)/2
	for i := 0; i < n; i++ {
		var s0, s1, s2, s3 float32
		for k := max(0, i-r); k <= min(n-1, i+r); k++ {
			q, wt := a[k*4:k*4+4:k*4+4], p.Kernel[k-i+r]
			s0, s1, s2, s3 = s0+q[0]*wt, s1+q[1]*wt, s2+q[2]*wt, s3+q[3]*wt
		}
		o := b[i*4 : i*4+4 : i*4+4]
		o[0], o[1], o[2], o[3] = s0, s1, s2, s3
	}
}

// rows4 blurs the rows of four-channel pixels.
func (p *Plan) rows4(pix []byte, w, h, stride int) {
	a, b := make([]float32, w*4), make([]float32, w*4)
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+w*4]
		nonzero := false
		for i, v := range row {
			a[i] = float32(v)
			nonzero = nonzero || v != 0
		}
		if !nonzero {
			continue
		}
		p.line4(a, b)
		for i := range row {
			row[i] = uint8(min(255, max(0, b[i]+0.5)))
		}
	}
}

// cols4 blurs the columns of four-channel pixels.
func (p *Plan) cols4(pix []byte, w, h, stride int) {
	// Columns go in strips, sliding the window down all of a strip's
	// columns at once, which keeps memory access sequential.
	const strip = 64
	sa, sb := make([]float32, h*strip*4), make([]float32, h*strip*4)
	sums := make([]float32, strip*4)
	for x0 := 0; x0 < w; x0 += strip {
		cw := min(strip, w-x0)
		m := cw * 4
		nonzero := false
		for y := 0; y < h; y++ {
			src := pix[y*stride+x0*4 : y*stride+x0*4+m]
			dst := sa[y*m : y*m+m]
			for i, v := range src {
				dst[i] = float32(v)
				nonzero = nonzero || v != 0
			}
		}
		if !nonzero {
			continue
		}
		a, b := sa[:h*m], sb[:h*m]
		if p.Kernel != nil {
			r := len(p.Kernel) / 2
			for y := 0; y < h; y++ {
				o := b[y*m : y*m+m]
				clear(o)
				for k := max(0, y-r); k <= min(h-1, y+r); k++ {
					wt := p.Kernel[k-y+r]
					for i, v := range a[k*m : k*m+m] {
						o[i] += v * wt
					}
				}
			}
			a, b = b, a
		}
		for _, bx := range p.boxes() {
			l, r := bx[0], bx[1]
			inv := 1 / float32(l+r+1)
			sm := sums[:m]
			clear(sm)
			for k := 0; k <= min(h-1, r); k++ {
				for i, v := range a[k*m : k*m+m] {
					sm[i] += v
				}
			}
			for y := 0; y < h; y++ {
				o := b[y*m : y*m+m]
				for i, v := range sm {
					o[i] = v * inv
				}
				if k := y + r + 1; k < h {
					for i, v := range a[k*m : k*m+m] {
						sm[i] += v
					}
				}
				if k := y - l; k >= 0 {
					for i, v := range a[k*m : k*m+m] {
						sm[i] -= v
					}
				}
			}
			a, b = b, a
		}
		for y := 0; y < h; y++ {
			dst := pix[y*stride+x0*4 : y*stride+x0*4+m]
			for i, v := range a[y*m : y*m+m] {
				dst[i] = uint8(min(255, max(0, v+0.5)))
			}
		}
	}
}

// capColour makes sure that rounding has not left a colour above its
// alpha.
func capColour(pix []byte, w, h, stride int) {
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+w*4]
		for i := 0; i < len(row); i += 4 {
			a := row[i+3]
			row[i], row[i+1], row[i+2] = min(row[i], a), min(row[i+1], a), min(row[i+2], a)
		}
	}
}

// PlaneXY blurs premultiplied four-channel pixels in place, rows with
// px and columns with py; a nil plan leaves that direction alone.
// Pixels outside count as transparent.
func PlaneXY(px, py *Plan, pix []byte, w, h, stride int) {
	if w <= 0 || h <= 0 || (px == nil && py == nil) {
		return
	}
	if px != nil {
		px.rows4(pix, w, h, stride)
	}
	if py != nil {
		py.cols4(pix, w, h, stride)
	}
	capColour(pix, w, h, stride)
}
