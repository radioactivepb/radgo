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
	return boxPlan(int(math.Floor(sigma*3*math.Sqrt(2*math.Pi)/4 + 0.5))), true
}

// boxVar is the variance of the three boxes boxPlan(d) makes.
func boxVar(d int) float64 {
	if d%2 == 1 {
		return float64(d*d-1) / 4
	}
	return float64(3*d*d+2*d-2) / 12
}

// boxPlan is three boxes of total width about 3d, as feGaussianBlur
// specifies.
func boxPlan(d int) blurPlan {
	var p blurPlan
	if d%2 == 1 {
		h := (d - 1) / 2
		p.boxes = [3][2]int{{h, h}, {h, h}, {h, h}}
		p.pad = 3 * h
	} else {
		h := d / 2
		p.boxes = [3][2]int{{h, h - 1}, {h - 1, h}, {h, h}}
		p.pad = 3 * h
	}
	return p
}

// line blurs n samples in a (in place, using b and, for box blurs, t of
// at least 2n as scratch), treating samples outside as zero. Kernel
// plans do not use t; callers pass nil.
//
// Box blurs keep unnormalised sums, which are whole numbers and exact in
// float64, and divide once at the end: running sums of rounded averages
// would make a sample's result depend on where the line starts, so a
// shadow cut by a clip would come out a level off its unclipped self.
func (p *blurPlan) line(a, b []float32, t []float64) {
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
	if len(t) < 2*n {
		panic("gfx: blur scratch shorter than 2n")
	}
	x, y := t[:n], t[n:2*n]
	for i, v := range a {
		x[i] = float64(v)
	}
	div := 1.0
	for _, bx := range p.boxes {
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

// blurPlane blurs a w×h plane of nch interleaved 8-bit channels, rows
// stride bytes apart, in place.
func (p *blurPlan) plane(pix []byte, w, h, stride, nch int) {
	if nch == 4 && p.kernel == nil {
		p.plane4(pix, w, h, stride)
		return
	}
	n := max(w, h)
	a, b := make([]float32, n), make([]float32, n)
	var t []float64
	if p.kernel == nil {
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
			p.line(a[:w], b[:w], t)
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
			p.line(a[:h], b[:h], t)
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
	_, ok := planBlur(sigma)
	r = r.Intersect(s.st.clip)
	if !ok || r.Empty() {
		return
	}
	w, h := r.Dx(), r.Dy()
	buf := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		copy(buf[y*w*4:], s.row(r.Min.X, r.Min.Y+y, w))
	}
	blurPix(buf, w, h, w*4, sigma)
	for y := 0; y < h; y++ {
		copy(s.row(r.Min.X, r.Min.Y+y, w), buf[y*w*4:])
	}
}

// DrawShadow paints the blurred shadow of p, filled under the current
// transform, offset by offset device pixels, as the HTML canvas does for
// shadowBlur (σ = blur/2, in device pixels) and shadowOffset. The clip,
// alpha and blend mode apply.
//
// Like Fill, an empty path draws nothing in any blend mode. A shadow of a
// non-empty path is composed even when c is transparent or the shadow
// cannot reach the clip, so the unbounded modes (Src, SrcIn, SrcOut,
// DstIn, DstAtop) clear the clip as Fill with a transparent colour does.
func (s *Surface) DrawShadow(p *Path, offset Point, blur float64, c Color) {
	if p == nil || p.Empty() || !finite(offset) {
		return
	}
	plan, _ := planBlur(blur / 2)
	ox, oy := toInt(math.Round(offset.X)), toInt(math.Round(offset.Y))
	polys := p.flatten(s.st.xf, s.tol())
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	if c.A == 0 {
		// A transparent source changes nothing under the bounded modes
		// and leaves the clip clear under the unbounded ones, wherever
		// the shape is, so skip rasterizing and blurring it.
		s.composeNothing()
		return
	}
	// Only shape within reach of the visible part matters, but it is
	// rasterized across its whole width within reach of the surface so
	// that the clip does not change its coverage (see rasterizer).
	shift := image.Pt(ox, oy)
	vis := box.Intersect(s.st.clip.Sub(shift).Inset(-plan.pad))
	if vis.Empty() {
		// Unbounded modes still clear the clip, as they do when the
		// shadow is in reach.
		s.composeNothing()
		return
	}
	frame := box.Intersect(s.Bounds().Sub(shift).Inset(-plan.pad))
	m := &Mask{W: vis.Dx(), H: vis.Dy(), Stride: vis.Dx(), X: vis.Min.X, Y: vis.Min.Y}
	m.Pix = make([]uint8, m.W*m.H)
	var r rasterizer
	r.reset(frame, vis)
	for _, pl := range polys {
		r.addPoly(pl.pts)
	}
	r.render(nil, p.Rule, maskPainter{m})
	if blur > 0 {
		m = BlurMask(m, blur/2)
	}
	s.DrawMask(m, ox, oy, c)
}

// line4 box-blurs n pixels of four interleaved channels with float sums (in place, using b as scratch).
func (p *blurPlan) line4(a, b []float32) {
	n := len(a) / 4
	for _, bx := range p.boxes {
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

// plane4 box-blurs premultiplied four-channel pixels, all channels at
// once, in floats.
func (p *blurPlan) plane4(pix []byte, w, h, stride int) {
	n := max(w, h)
	a, b := make([]float32, n*4), make([]float32, n*4)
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
		p.line4(a[:w*4], b[:w*4])
		for i := range row {
			row[i] = uint8(min(255, b[i]+0.5))
		}
	}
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
		for _, bx := range p.boxes {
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
				dst[i] = uint8(min(255, v+0.5))
			}
		}
	}
	// Rounding must not leave a colour above its alpha.
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+w*4]
		for i := 0; i < len(row); i += 4 {
			a := row[i+3]
			row[i], row[i+1], row[i+2] = min(row[i], a), min(row[i+1], a), min(row[i+2], a)
		}
	}
}

// blurPix blurs premultiplied B, G, R, A pixels in place with a Gaussian
// of standard deviation sigma, pixels outside counting as transparent.
// Large blurs run on a copy downsampled by 2, 4 or 8 and are scaled back
// up bilinearly, as browsers do: the result differs from the full-size
// blur by a few levels at most, at a fraction of the cost.
func blurPix(pix []byte, w, h, stride int, sigma float64) {
	f := 1
	for f < 8 && sigma/float64(2*f) >= 4 {
		f *= 2
	}
	if f == 1 {
		if p, ok := planBlur(sigma); ok {
			p.plane(pix, w, h, stride, 4)
		}
		return
	}
	sigma = min(sigma, MaxBlurSigma)
	// Averaging f×f blocks and scaling back up bilinearly add
	// (f²-1)/12 and f²/6 of variance; the small blur makes up the rest
	// of σ², with the box widths whose variance comes closest.
	ff := float64(f * f)
	want := (sigma*sigma - (ff-1)/12 - ff/6) / ff
	d := max(2, int(math.Sqrt(4*want+1)))
	for boxVar(d+1) <= want || math.Abs(boxVar(d+1)-want) < math.Abs(boxVar(d)-want) {
		d++
	}
	p := boxPlan(d)
	m := p.pad + 1
	cw, ch := (w+f-1)/f, (h+f-1)/f
	sw, sh := cw+2*m, ch+2*m
	small := make([]byte, sw*sh*4)
	acc := make([]uint32, cw*4)
	inv := 1 / float32(ff)
	for cy := 0; cy < ch; cy++ {
		clear(acc)
		for y := cy * f; y < min(h, cy*f+f); y++ {
			row := pix[y*stride : y*stride+w*4]
			for x := 0; x < w; x++ {
				a := acc[x/f*4 : x/f*4+4 : x/f*4+4]
				q := row[x*4 : x*4+4 : x*4+4]
				a[0] += uint32(q[0])
				a[1] += uint32(q[1])
				a[2] += uint32(q[2])
				a[3] += uint32(q[3])
			}
		}
		dst := small[((cy+m)*sw+m)*4:]
		for i, v := range acc {
			dst[i] = uint8(float32(v)*inv + 0.5)
		}
	}
	p.plane(small, sw, sh, sw*4, 4)

	// Bilinear back up: full-size pixel x samples small x (x+0.5)/f-0.5,
	// with 8-bit weights. Each pair of small rows is interpolated across
	// once, for the f output rows between them.
	type tap struct{ i, fr uint32 }
	taps := func(n int) []tap {
		ts := make([]tap, n)
		for x := range ts {
			u := (float64(x)+0.5)/float64(f) - 0.5 + float64(m)
			i := math.Floor(u)
			ts[x] = tap{uint32(i), uint32(math.Round((u - i) * 256))}
		}
		return ts
	}
	tx, ty := taps(w), taps(h)
	across := func(dst []uint32, row []byte) {
		for x, u := range tx {
			q := row[u.i*4 : u.i*4+8 : u.i*4+8]
			o := dst[x*4 : x*4+4 : x*4+4]
			for c := range 4 {
				o[c] = uint32(q[c])*(256-u.fr) + uint32(q[c+4])*u.fr
			}
		}
	}
	h0, h1 := make([]uint32, w*4), make([]uint32, w*4)
	cur := ^uint32(0) - 1 // no row yet
	for y := 0; y < h; y++ {
		t := ty[y]
		if t.i != cur {
			if t.i == cur+1 {
				h0, h1 = h1, h0
			} else {
				across(h0, small[t.i*uint32(sw)*4:])
			}
			across(h1, small[(t.i+1)*uint32(sw)*4:])
			cur = t.i
		}
		row := pix[y*stride : y*stride+w*4]
		for i := range row {
			row[i] = uint8((h0[i]*(256-t.fr) + h1[i]*t.fr + 1<<15) >> 16)
		}
	}
}
