package gfx

import (
	"image"
	"math"

	blurcore "git.radon.win/radon/radgo/internal/blur"
)

// Filter is a chain of filter functions applied in order, as in CSS's
// filter and backdrop-filter properties. Colour functions work on
// unpremultiplied sRGB values from 0 to 1 and clamp each result to that
// range, as browsers do for the CSS shorthand functions. Lengths are in
// device pixels.
type Filter []FilterFunc

// FilterFunc is one step of a Filter. Make one with Blur, Brightness,
// Contrast, Grayscale, HueRotate, Invert, Opacity, Saturate, Sepia,
// ColorMatrix or DropShadow.
type FilterFunc struct {
	kind   filterKind
	sigma  float64     // blur, drop shadow
	m      [20]float64 // colour matrix
	offset Point       // drop shadow
	color  Color       // drop shadow
}

type filterKind uint8

const (
	filterNone filterKind = iota
	filterMatrix
	filterBlur
	filterShadow
)

// MaxFilterReach caps how far, in device pixels, a filter layer reaches
// beyond its clip for content that blurs or casts a shadow into it.
const MaxFilterReach = 512

func amount(a float64, lo, hi float64) (float64, bool) {
	if math.IsNaN(a) || math.IsInf(a, 0) {
		return 0, false
	}
	return max(lo, min(a, hi)), true
}

func matrixFunc(m [20]float64) FilterFunc { return FilterFunc{kind: filterMatrix, m: m} }

// Blur is CSS blur(): a Gaussian blur of standard deviation sigma.
func Blur(sigma float64) FilterFunc {
	s, ok := amount(sigma, 0, MaxBlurSigma)
	if !ok || s*s == 0 { // too small to be a blur
		return FilterFunc{}
	}
	return FilterFunc{kind: filterBlur, sigma: s}
}

// Brightness is CSS brightness(): 0 is black, 1 unchanged, above 1
// brighter.
func Brightness(a float64) FilterFunc {
	a, ok := amount(a, 0, 1e6)
	if !ok {
		return FilterFunc{}
	}
	return matrixFunc([20]float64{a, 0, 0, 0, 0, 0, a, 0, 0, 0, 0, 0, a, 0, 0, 0, 0, 0, 1, 0})
}

// Contrast is CSS contrast(): 0 is grey, 1 unchanged.
func Contrast(a float64) FilterFunc {
	a, ok := amount(a, 0, 1e6)
	if !ok {
		return FilterFunc{}
	}
	o := 0.5 - 0.5*a
	return matrixFunc([20]float64{a, 0, 0, 0, o, 0, a, 0, 0, o, 0, 0, a, 0, o, 0, 0, 0, 1, 0})
}

// Grayscale is CSS grayscale(): 1 is fully grey.
func Grayscale(a float64) FilterFunc {
	a, ok := amount(a, 0, 1)
	if !ok {
		return FilterFunc{}
	}
	s := 1 - a
	return matrixFunc([20]float64{
		0.2126 + 0.7874*s, 0.7152 - 0.7152*s, 0.0722 - 0.0722*s, 0, 0,
		0.2126 - 0.2126*s, 0.7152 + 0.2848*s, 0.0722 - 0.0722*s, 0, 0,
		0.2126 - 0.2126*s, 0.7152 - 0.7152*s, 0.0722 + 0.9278*s, 0, 0,
		0, 0, 0, 1, 0,
	})
}

// Sepia is CSS sepia(): 1 is fully sepia.
func Sepia(a float64) FilterFunc {
	a, ok := amount(a, 0, 1)
	if !ok {
		return FilterFunc{}
	}
	s := 1 - a
	return matrixFunc([20]float64{
		0.393 + 0.607*s, 0.769 - 0.769*s, 0.189 - 0.189*s, 0, 0,
		0.349 - 0.349*s, 0.686 + 0.314*s, 0.168 - 0.168*s, 0, 0,
		0.272 - 0.272*s, 0.534 - 0.534*s, 0.131 + 0.869*s, 0, 0,
		0, 0, 0, 1, 0,
	})
}

// Saturate is CSS saturate(): 0 is grey, 1 unchanged, above 1
// oversaturated.
func Saturate(s float64) FilterFunc {
	s, ok := amount(s, 0, 1e6)
	if !ok {
		return FilterFunc{}
	}
	return matrixFunc([20]float64{
		0.213 + 0.787*s, 0.715 - 0.715*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 + 0.285*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 - 0.715*s, 0.072 + 0.928*s, 0, 0,
		0, 0, 0, 1, 0,
	})
}

// HueRotate is CSS hue-rotate(), by rad radians.
func HueRotate(rad float64) FilterFunc {
	if math.IsNaN(rad) || math.IsInf(rad, 0) {
		return FilterFunc{}
	}
	c, s := math.Cos(rad), math.Sin(rad)
	return matrixFunc([20]float64{
		0.213 + 0.787*c - 0.213*s, 0.715 - 0.715*c - 0.715*s, 0.072 - 0.072*c + 0.928*s, 0, 0,
		0.213 - 0.213*c + 0.143*s, 0.715 + 0.285*c + 0.140*s, 0.072 - 0.072*c - 0.283*s, 0, 0,
		0.213 - 0.213*c - 0.787*s, 0.715 - 0.715*c + 0.715*s, 0.072 + 0.928*c + 0.072*s, 0, 0,
		0, 0, 0, 1, 0,
	})
}

// Invert is CSS invert(): 1 is fully inverted.
func Invert(a float64) FilterFunc {
	a, ok := amount(a, 0, 1)
	if !ok {
		return FilterFunc{}
	}
	k := 1 - 2*a
	return matrixFunc([20]float64{k, 0, 0, 0, a, 0, k, 0, 0, a, 0, 0, k, 0, a, 0, 0, 0, 1, 0})
}

// Opacity is CSS opacity() as a filter function: it scales alpha by a.
func Opacity(a float64) FilterFunc {
	a, ok := amount(a, 0, 1)
	if !ok {
		return FilterFunc{}
	}
	return matrixFunc([20]float64{1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, a, 0})
}

// ColorMatrix is SVG's feColorMatrix type="matrix": rows for red,
// green, blue and alpha, each with four weights and an offset, over
// unpremultiplied values from 0 to 1. A matrix with a non-finite entry is
// ignored.
func ColorMatrix(m [20]float64) FilterFunc {
	for _, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return FilterFunc{}
		}
	}
	return matrixFunc(m)
}

// DropShadow is CSS drop-shadow(): the input's alpha, offset, blurred
// with a standard deviation of blur/2 and coloured c, drawn under it.
func DropShadow(offset Point, blur float64, c Color) FilterFunc {
	b, ok := amount(blur, 0, 2*MaxBlurSigma)
	if !ok || !finite(offset) {
		return FilterFunc{}
	}
	off := Point{max(-MaxFilterReach, min(offset.X, MaxFilterReach)), max(-MaxFilterReach, min(offset.Y, MaxFilterReach))}
	sigma := b / 2
	if sigma*sigma == 0 {
		sigma = 0
	}
	return FilterFunc{kind: filterShadow, sigma: sigma, offset: off, color: c}
}

// reach is how far, in device pixels, the filter can move content.
func (f Filter) reach() int {
	r := 0
	for _, fn := range f {
		switch fn.kind {
		case filterBlur:
			p, _ := blurcore.New(fn.sigma)
			r += p.Pad
		case filterShadow:
			p, _ := blurcore.New(fn.sigma)
			r += p.Pad + int(math.Ceil(max(math.Abs(fn.offset.X), math.Abs(fn.offset.Y))))
		}
	}
	return min(r, MaxFilterReach)
}

// FilterStep is one step of a Filter that does something, as
// Filter.Steps tells it: a colour matrix, a blur, or a drop shadow.
//
// Experimental: made for gfx/gpu, and may change with it.
type FilterStep struct {
	Matrix *[20]float64 // as for ColorMatrix, or nil
	Sigma  float64      // of a blur or a shadow
	Pad    int          // the mirrored border that BackdropFilter adds for that blur
	Shadow bool
	Offset image.Point // of the shadow, in whole pixels
	Color  Color       // of the shadow
}

// Steps returns the steps of f that do something, in order, and how far
// in device pixels the filter can move content, at most MaxFilterReach.
// It is for running filters on another backend.
//
// Experimental: made for gfx/gpu, and may change with it.
func (f Filter) Steps() ([]FilterStep, int) {
	var out []FilterStep
	for _, fn := range f {
		p, _ := blurcore.New(fn.sigma)
		switch fn.kind {
		case filterMatrix:
			m := fn.m
			out = append(out, FilterStep{Matrix: &m})
		case filterBlur:
			out = append(out, FilterStep{Sigma: fn.sigma, Pad: p.Pad})
		case filterShadow:
			out = append(out, FilterStep{Sigma: fn.sigma, Pad: p.Pad, Shadow: true, Offset: fn.shift(), Color: fn.color})
		}
	}
	return out, f.reach()
}

// shift is a shadow's offset in whole pixels.
func (f FilterFunc) shift() image.Point {
	return image.Pt(int(math.Round(f.offset.X)), int(math.Round(f.offset.Y)))
}

// apply runs f over a w×h premultiplied B, G, R, A buffer. With mirror,
// blurs see the buffer's edges reflected (backdrop-filter); otherwise
// pixels outside are transparent.
func (f Filter) apply(pix []byte, w, h, stride int, mirror bool) {
	for i := 0; i < len(f); {
		switch f[i].kind {
		case filterMatrix:
			j := i
			for j < len(f) && (f[j].kind == filterMatrix || f[j].kind == filterNone) {
				j++
			}
			applyMatrices(f[i:j], pix, w, h, stride)
			i = j
			continue
		case filterBlur:
			blurBuffer(pix, w, h, stride, f[i].sigma, mirror)
		case filterShadow:
			dropShadow(pix, w, h, stride, f[i], mirror)
		}
		i++
	}
}

// applyMatrices runs a run of colour matrices on each pixel.
func applyMatrices(fs []FilterFunc, pix []byte, w, h, stride int) {
	var ms [][20]float64
	keepClear := true // transparent pixels stay transparent
	for _, f := range fs {
		if f.kind == filterMatrix {
			ms = append(ms, f.m)
			keepClear = keepClear && f.m[19] <= 0
		}
	}
	if len(ms) == 0 {
		return
	}
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+w*4]
		for i := 0; i < len(row); i += 4 {
			a8 := row[i+3]
			if a8 == 0 && keepClear {
				continue
			}
			var r, g, b, a float64
			if a8 != 0 {
				a = float64(a8) / 255
				r, g, b = float64(row[i+2])/255/a, float64(row[i+1])/255/a, float64(row[i])/255/a
			}
			for k := range ms {
				m := &ms[k]
				r, g, b, a = clamp01(m[0]*r+m[1]*g+m[2]*b+m[3]*a+m[4]),
					clamp01(m[5]*r+m[6]*g+m[7]*b+m[8]*a+m[9]),
					clamp01(m[10]*r+m[11]*g+m[12]*b+m[13]*a+m[14]),
					clamp01(m[15]*r+m[16]*g+m[17]*b+m[18]*a+m[19])
			}
			row[i] = uint8(b*a*255 + 0.5)
			row[i+1] = uint8(g*a*255 + 0.5)
			row[i+2] = uint8(r*a*255 + 0.5)
			row[i+3] = uint8(a*255 + 0.5)
		}
	}
}

func clamp01(v float64) float64 {
	if v > 0 {
		return min(v, 1)
	}
	return 0
}

// mirrorIndex reflects i into [0, n), repeating the edge pixel.
func mirrorIndex(i, n int) int {
	m := i % (2 * n)
	if m < 0 {
		m += 2 * n
	}
	if m >= n {
		m = 2*n - 1 - m
	}
	return m
}

// blurBuffer blurs a buffer in place, its edges transparent or mirrored.
func blurBuffer(pix []byte, w, h, stride int, sigma float64, mirror bool) {
	p, ok := blurcore.New(sigma)
	if !ok || w == 0 || h == 0 {
		return
	}
	if !mirror {
		blurPix(pix, w, h, stride, sigma)
		return
	}
	d := p.Pad
	pw, ph := w+2*d, h+2*d
	buf := make([]byte, pw*ph*4)
	for y := 0; y < ph; y++ {
		src := pix[mirrorIndex(y-d, h)*stride:]
		dst := buf[y*pw*4:]
		for x := 0; x < pw; x++ {
			sx := mirrorIndex(x-d, w) * 4
			copy(dst[x*4:x*4+4], src[sx:sx+4])
		}
	}
	blurPix(buf, pw, ph, pw*4, sigma)
	for y := 0; y < h; y++ {
		copy(pix[y*stride:y*stride+w*4], buf[((y+d)*pw+d)*4:])
	}
}

// dropShadow draws the buffer's shadow under it.
func dropShadow(pix []byte, w, h, stride int, f FilterFunc, mirror bool) {
	if w == 0 || h == 0 {
		return
	}
	ox, oy := f.shift().X, f.shift().Y
	m := &Mask{W: w, H: h, Stride: w, Pix: make([]uint8, w*h)}
	for y := 0; y < h; y++ {
		sy := y - oy
		if sy < 0 || sy >= h {
			continue
		}
		for x := 0; x < w; x++ {
			if sx := x - ox; sx >= 0 && sx < w {
				m.Pix[y*w+x] = pix[sy*stride+sx*4+3]
			}
		}
	}
	if f.sigma > 0 {
		sh := make([]byte, w*h*4)
		for i, a := range m.Pix {
			sh[i*4+3] = a
		}
		blurBuffer(sh, w, h, w*4, f.sigma, mirror)
		for i := range m.Pix {
			m.Pix[i] = sh[i*4+3]
		}
	}
	c := f.color.premul()
	for y := 0; y < h; y++ {
		row := pix[y*stride : y*stride+w*4]
		for x := 0; x < w; x++ {
			k := m.Pix[y*w+x]
			if k == 0 {
				continue
			}
			d := row[x*4 : x*4+4 : x*4+4]
			s := [4]uint8{mul255(c.b, k), mul255(c.g, k), mul255(c.r, k), mul255(c.a, k)}
			// The input goes over the shadow.
			ia := 255 - d[3]
			for i := range 4 {
				d[i] += mul255(s[i], ia)
			}
		}
	}
}

// SaveFilterLayer is SaveLayer with a filter run over the layer before
// it is composited at the matching Restore, as for CSS's filter
// property. Content up to the filter's reach (at most MaxFilterReach)
// outside the clip is drawn too, so that it can blur or cast a shadow
// into view; the result is clipped as usual.
func (s *Surface) SaveFilterLayer(alpha float64, mode BlendMode, f Filter) {
	s.SaveLayer(alpha, mode)
	f = compact(f)
	if len(f) == 0 {
		return
	}
	l := s.layer
	l.filter = f
	if l.box.Empty() {
		return
	}
	if e := f.reach(); e > 0 {
		l.box = l.box.Inset(-e)
		l.stride = l.box.Dx() * 4
		l.pix = make([]byte, l.stride*l.box.Dy())
		s.st.clip = l.box
	}
}

// compact copies f without its no-op steps.
func compact(f Filter) Filter {
	var out Filter
	for _, fn := range f {
		if fn.kind != filterNone {
			out = append(out, fn)
		}
	}
	return out
}

// BackdropFilter runs f over what is already drawn inside p (filled
// under the current transform, non-zero or even-odd by its rule) and
// puts the result back in its place, as CSS's backdrop-filter does for
// an element's border box. The filter sees the pixels inside p's
// bounding box, with blurs mirroring them at its edges. The clip
// applies; alpha and blend mode do not.
func (s *Surface) BackdropFilter(p *Path, f Filter) {
	f = compact(f)
	if p == nil || p.Empty() || len(f) == 0 {
		return
	}
	polys := p.flatten(s.st.xf, s.tol())
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	frame := box.Intersect(s.Bounds()) // see fillPolys
	box = box.Intersect(s.bounds())
	vis := box.Intersect(s.st.clip)
	if vis.Empty() {
		return
	}
	// Coverage of the shape within the clip.
	m := &Mask{W: vis.Dx(), H: vis.Dy(), Stride: vis.Dx(), X: vis.Min.X, Y: vis.Min.Y}
	m.Pix = make([]uint8, m.W*m.H)
	var r rasterizer
	r.reset(frame, vis)
	for _, pl := range polys {
		r.addPoly(pl.pts)
	}
	r.render(nil, p.Rule, maskPainter{m})

	w, h := box.Dx(), box.Dy()
	buf := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		copy(buf[y*w*4:], s.row(box.Min.X, box.Min.Y+y, w))
	}
	f.apply(buf, w, h, w*4, true)
	for y := vis.Min.Y; y < vis.Max.Y; y++ {
		dst := s.row(vis.Min.X, y, vis.Dx())
		src := buf[((y-box.Min.Y)*w+vis.Min.X-box.Min.X)*4:]
		cov := m.Pix[(y-vis.Min.Y)*m.Stride:][:m.W]
		var crow []uint8
		if s.st.cm != nil {
			crow = s.st.cm.rowAt(y, vis.Min.X, vis.Dx())
		}
		for x := range cov {
			k := cov[x]
			if crow != nil {
				k = mul255(k, crow[x])
			}
			if k == 0 {
				continue
			}
			d := dst[x*4 : x*4+4 : x*4+4]
			if k == 255 {
				copy(d, src[x*4:x*4+4])
				continue
			}
			for i := range 4 {
				d[i] = uint8((int(src[x*4+i])*int(k) + int(d[i])*int(255-k) + 127) / 255)
			}
		}
	}
}

// bounds is the drawing target's extent: the surface, or the innermost
// layer.
func (s *Surface) bounds() image.Rectangle {
	if s.layer != nil {
		return s.layer.box
	}
	return image.Rect(0, 0, s.W, s.H)
}
