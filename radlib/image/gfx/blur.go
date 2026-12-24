package gfx

import (
	"image"
	"math"

	blurcore "git.radon.win/radon/radgo/radlib/image/gfx/internal/blur"
)

// MaxBlurSigma caps the standard deviation of blurs and shadows, in
// device pixels, so a hostile radius cannot demand huge buffers.
const MaxBlurSigma = 256

// BlurMask returns m blurred with a Gaussian of standard deviation sigma
// (in pixels), grown to hold the spread. It returns m itself when sigma
// is not positive.
func BlurMask(m *Mask, sigma float64) *Mask {
	p, ok := blurcore.New(sigma)
	if m == nil || !ok {
		return m
	}
	out := &Mask{W: m.W + 2*p.Pad, H: m.H + 2*p.Pad, X: m.X - p.Pad, Y: m.Y - p.Pad}
	out.Stride = out.W
	out.Pix = make([]uint8, out.W*out.H)
	for y := 0; y < m.H; y++ {
		copy(out.Pix[(y+p.Pad)*out.Stride+p.Pad:], m.Pix[y*m.Stride:y*m.Stride+m.W])
	}
	p.Plane(out.Pix, out.W, out.H, out.Stride, 1)
	return out
}

// Blur blurs the pixels inside r (device pixels, within the clip) with a
// Gaussian of standard deviation sigma, as CSS's blur() filter does;
// pixels outside r count as transparent. The transform, path clip,
// alpha and blend mode do not apply.
func (s *Surface) Blur(r image.Rectangle, sigma float64) {
	_, ok := blurcore.New(sigma)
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
	plan, _ := blurcore.New(blur / 2)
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
	vis := box.Intersect(s.st.clip.Sub(shift).Inset(-plan.Pad))
	if vis.Empty() {
		// Unbounded modes still clear the clip, as they do when the
		// shadow is in reach.
		s.composeNothing()
		return
	}
	frame := box.Intersect(s.Bounds().Sub(shift).Inset(-plan.Pad))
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

// blurPlan is how blurPix blurs: the factor that it shrinks the pixels by
// first, and the blur that it runs at that size. ok is false when sigma
// is not positive.
func blurPlan(sigma float64) (f int, p blurcore.Plan, ok bool) {
	f = 1
	for f < 8 && sigma/float64(2*f) >= 4 {
		f *= 2
	}
	if f == 1 {
		p, ok = blurcore.New(sigma)
		return f, p, ok
	}
	sigma = min(sigma, MaxBlurSigma)
	// Averaging f×f blocks and scaling back up bilinearly add
	// (f²-1)/12 and f²/6 of variance; the small blur makes up the rest
	// of σ², with the box widths whose variance comes closest.
	ff := float64(f * f)
	want := (sigma*sigma - (ff-1)/12 - ff/6) / ff
	d := max(2, int(math.Sqrt(4*want+1)))
	for blurcore.BoxVar(d+1) <= want || math.Abs(blurcore.BoxVar(d+1)-want) < math.Abs(blurcore.BoxVar(d)-want) {
		d++
	}
	return f, blurcore.Box(d), true
}

// BlurKernel tells how a Surface blurs colour pixels with a Gaussian of
// standard deviation sigma, so that another backend can do the same: it
// averages blocks of scale x scale pixels (1, 2, 4 or 8), convolves them
// with weights along the rows and then along the columns, and scales the
// result back up bilinearly. The weights are symmetric, of odd number,
// and add up to 1. They are nil when sigma is not positive.
//
// Experimental: new in 0.5.
func BlurKernel(sigma float64) (scale int, weights []float32) {
	f, p, ok := blurPlan(sigma)
	if !ok {
		return 1, nil
	}
	if p.Kernel != nil {
		return f, p.Kernel
	}
	// The three boxes in one, counted in whole numbers, which keeps it
	// symmetric.
	count, all := []float64{1}, 1.0
	for _, b := range p.Boxes {
		n := b[0] + b[1] + 1
		next := make([]float64, len(count)+n-1)
		for i, v := range count {
			for k := range n {
				next[i+k] += v
			}
		}
		count, all = next, all*float64(n)
	}
	weights = make([]float32, len(count))
	for i, v := range count {
		weights[i] = float32(v / all)
	}
	return f, weights
}

// blurPix blurs premultiplied B, G, R, A pixels in place with a Gaussian
// of standard deviation sigma, pixels outside counting as transparent.
// Large blurs run on a copy downsampled by 2, 4 or 8 and are scaled back
// up bilinearly, as browsers do: the result differs from the full-size
// blur by a few levels at most, at a fraction of the cost.
func blurPix(pix []byte, w, h, stride int, sigma float64) {
	f, p, ok := blurPlan(sigma)
	if !ok {
		return
	}
	if f == 1 {
		p.Plane(pix, w, h, stride, 4)
		return
	}
	ff := float64(f * f)
	m := p.Pad + 1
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
	p.Plane(small, sw, sh, sw*4, 4)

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
