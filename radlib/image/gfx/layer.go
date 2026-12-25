package gfx

import (
	"encoding/binary"
	"image"
	"math"
)

// BlendMode is how drawing combines with what is already there: the
// Porter-Duff operators and the blend modes of the W3C Compositing and
// Blending spec, which are the HTML canvas's globalCompositeOperation
// values and CSS's mix-blend-mode.
//
// Five of them, Src, SrcIn, SrcOut, DstIn and DstAtop, also clear what the
// shape doesn't cover, in all of the clip, as they do on an HTML canvas:
// FillRect with Src leaves nothing but that rectangle. To replace only the
// pixels of a rectangle, by a see-through colour for example, clip to it
// and call Clear, which is also faster:
//
//	c.Save()
//	c.ClipRect(r)
//	c.Clear(color)
//	c.Restore()
type BlendMode uint8

const (
	SrcOver    BlendMode = iota // "source-over", the default
	Src                         // "copy"; clears the rest of the clip
	SrcIn                       // "source-in"; clears the rest of the clip
	SrcOut                      // "source-out"; clears the rest of the clip
	SrcAtop                     // "source-atop"
	DstOver                     // "destination-over"
	DstIn                       // "destination-in"; clears the rest of the clip
	DstOut                      // "destination-out"
	DstAtop                     // "destination-atop"; clears the rest of the clip
	Xor                         // "xor"
	Plus                        // "lighter"
	Multiply                    // the rest are blend modes over source-over
	Screen                      // "screen"
	Overlay                     // "overlay"
	Darken                      // "darken"
	Lighten                     // "lighten"
	ColorDodge                  // "color-dodge"
	ColorBurn                   // "color-burn"
	HardLight                   // "hard-light"
	SoftLight                   // "soft-light"
	Difference                  // "difference"
	Exclusion                   // "exclusion"
	Hue                         // "hue"
	Saturation                  // "saturation"
	ColorMode                   // "color"
	Luminosity                  // "luminosity"
)

// unbounded modes change pixels the source does not touch (they clear
// them), so the whole clip takes part, as in the HTML canvas.
func (m BlendMode) unbounded() bool {
	switch m {
	case Src, SrcIn, SrcOut, DstIn, DstAtop:
		return true
	}
	return false
}

// SetAlpha sets the opacity applied to everything drawn from now on,
// from 0 to 1 (the canvas's globalAlpha). Clear ignores it. It is part
// of the state Save and Restore keep.
func (s *Surface) SetAlpha(a float64) {
	if !(a >= 0) {
		a = 0
	}
	s.st.fade = 255 - uint8(math.Round(min(a, 1)*255))
}

// Alpha returns the opacity set by SetAlpha, which keeps it to the
// nearest 1/255.
func (s *Surface) Alpha() float64 { return float64(255-s.st.fade) / 255 }

// SetBlendMode sets how drawing combines with the pixels below. Clear
// ignores it. It is part of the state Save and Restore keep.
func (s *Surface) SetBlendMode(m BlendMode) {
	if m > Luminosity {
		m = SrcOver
	}
	s.st.mode = m
}

// BlendMode returns the mode set by SetBlendMode.
func (s *Surface) BlendMode() BlendMode { return s.st.mode }

// layer is an offscreen target covering box, in device pixels.
type layer struct {
	pix    []byte
	stride int
	box    image.Rectangle
	alpha  uint8
	mode   BlendMode
	cm     *clipMask // the path clip it is composited through
	depth  int       // len(stack) after its Save
	under  *layer
	filter Filter          // run over the layer before compositing
	out    image.Rectangle // what is composited; box minus a filter's reach
}

// SaveLayer saves the state, like Save, and sends drawing to a
// transparent offscreen layer until the matching Restore, which
// composites the layer onto what was below with opacity alpha (0 to 1)
// and mode, through the clip in effect at SaveLayer. This is group
// opacity and blending, as for CSS opacity and mix-blend-mode. Inside the
// layer, alpha and blend mode start at 1 and SrcOver.
func (s *Surface) SaveLayer(alpha float64, mode BlendMode) {
	s.Save()
	if !(alpha >= 0) {
		alpha = 0
	}
	if mode > Luminosity {
		mode = SrcOver
	}
	box := s.st.clip
	if !mode.unbounded() && s.st.cm != nil {
		box = box.Intersect(s.st.cm.box)
	}
	l := &layer{
		box:    box,
		stride: box.Dx() * 4,
		alpha:  uint8(math.Round(min(alpha, 1) * 255)),
		mode:   mode,
		cm:     s.st.cm,
		depth:  len(s.stack),
		under:  s.layer,
		out:    box,
	}
	l.pix = make([]byte, l.stride*box.Dy())
	s.layer = l
	s.st.cm = nil
	s.st.fade = 0
	s.st.mode = SrcOver
}

// row returns n pixels of the drawing target starting at device (x, y):
// the surface itself, whose Freeze ends as they will be written, or the
// innermost layer.
func (s *Surface) row(x, y, n int) []byte {
	if l := s.layer; l != nil {
		i := (y-l.box.Min.Y)*l.stride + (x-l.box.Min.X)*4
		return l.pix[i : i+n*4 : i+n*4]
	}
	if s.frozen != 0 {
		s.frozen = 0
	}
	return s.Pix[y*s.Stride+x*4:][: n*4 : n*4]
}

// popLayer composites the innermost layer onto the target below it.
func (s *Surface) popLayer() {
	l := s.layer
	s.layer = l.under
	if l.out.Empty() {
		return
	}
	if len(l.filter) > 0 {
		l.filter.apply(l.pix, l.box.Dx(), l.box.Dy(), l.stride, false)
	}
	n := l.out.Dx()
	for y := l.out.Min.Y; y < l.out.Max.Y; y++ {
		src := l.pix[(y-l.box.Min.Y)*l.stride+(l.out.Min.X-l.box.Min.X)*4:][:n*4]
		dst := s.row(l.out.Min.X, y, n)
		var mrow []uint8
		if l.cm != nil {
			mrow = l.cm.rowAt(y, l.out.Min.X, n)
		}
		compositeRow(dst, src, l.mode, l.alpha, mrow)
	}
}

// rowAt returns n coverage values of the mask from device (x, y); pixels
// outside the mask are 0.
func (m *clipMask) rowAt(y, x, n int) []uint8 {
	out := make([]uint8, n)
	if y < m.box.Min.Y || y >= m.box.Max.Y {
		return out
	}
	r := m.row(y)
	for i := range out {
		if xx := x + i - m.box.Min.X; xx >= 0 && xx < len(r) {
			out[i] = r[xx]
		}
	}
	return out
}

// compose runs draw so that the current blend mode applies: modes other
// than SrcOver draw into a temporary layer over box (the shape's device
// bounds; the whole clip for unbounded modes) that is then composited.
func (s *Surface) compose(box image.Rectangle, draw func()) {
	if s.st.mode == SrcOver {
		draw()
		return
	}
	if s.st.mode.unbounded() {
		box = s.st.clip
	} else {
		box = box.Intersect(s.st.clip)
	}
	if box.Empty() {
		return
	}
	saved := s.st
	clip := s.st.clip
	s.st.clip = box
	s.SaveLayer(s.Alpha(), saved.mode)
	draw()
	s.Restore()
	s.st = saved
	s.st.clip = clip
}

// composeNothing composes a shape that covers no pixels: under an
// unbounded mode that still clears the clip, as for any shape outside
// it, so early returns for out-of-reach shapes call it to stay
// clip-invariant.
func (s *Surface) composeNothing() {
	if s.st.mode.unbounded() {
		s.compose(image.Rectangle{}, func() {})
	}
}

// compositeRow combines layer pixels src onto dst with mode, scaling the
// source by alpha and the result's strength by mask coverage (nil means
// full).
func compositeRow(dst, src []byte, mode BlendMode, alpha uint8, mask []uint8) {
	for j := 0; j*4 < len(src); j++ {
		k := uint32(alpha)
		if mask != nil {
			k = uint32(mul255(alpha, mask[j]))
		}
		sv := binary.LittleEndian.Uint32(src[j*4:])
		d := dst[j*4 : j*4+4 : j*4+4]
		dv := binary.LittleEndian.Uint32(d)
		if mode == SrcOver {
			if k != 255 {
				sv = scale32(sv, k)
			}
			if sv>>24 == 255 {
				binary.LittleEndian.PutUint32(d, sv)
			} else if sv != 0 {
				binary.LittleEndian.PutUint32(d, over32(dv, sv))
			}
			continue
		}
		if mask == nil {
			sv = scale32(sv, k)
			binary.LittleEndian.PutUint32(d, blendPixel(sv, dv, mode))
			continue
		}
		// Coverage of the clip blends between the result and the
		// untouched pixel; the group opacity scales the source.
		sv = scale32(sv, uint32(alpha))
		r := blendPixel(sv, dv, mode)
		m := uint32(mask[j])
		if m != 255 {
			r = scale32(r, m) + scale32(dv, 255-m)
		}
		binary.LittleEndian.PutUint32(d, r)
	}
}

// blendPixel composites premultiplied src onto premultiplied dst, both
// packed little-endian B, G, R, A.
func blendPixel(src, dst uint32, mode BlendMode) uint32 {
	const k = 1.0 / 255
	sa, da := float64(src>>24)*k, float64(dst>>24)*k
	var sc, dc [3]float64 // premultiplied B, G, R
	for i := 0; i < 3; i++ {
		sc[i] = float64(src>>(8*i)&255) * k
		dc[i] = float64(dst>>(8*i)&255) * k
	}
	var oc [3]float64
	var oa float64
	pd := func(fa, fb float64) {
		for i := range oc {
			oc[i] = sc[i]*fa + dc[i]*fb
		}
		oa = sa*fa + da*fb
	}
	switch mode {
	case Src:
		pd(1, 0)
	case SrcIn:
		pd(da, 0)
	case SrcOut:
		pd(1-da, 0)
	case SrcAtop:
		pd(da, 1-sa)
	case DstOver:
		pd(1-da, 1)
	case DstIn:
		pd(0, sa)
	case DstOut:
		pd(0, 1-sa)
	case DstAtop:
		pd(1-da, sa)
	case Xor:
		pd(1-da, 1-sa)
	case Plus:
		for i := range oc {
			oc[i] = min(1, sc[i]+dc[i])
		}
		oa = min(1, sa+da)
	default:
		// co = cs(1-ab) + cb(1-as) + as·ab·B(Cb, Cs), on unpremultiplied
		// colours, in R, G, B order for the non-separable modes.
		var cs, cb [3]float64
		for i := 0; i < 3; i++ {
			if sa > 0 {
				cs[2-i] = sc[i] / sa
			}
			if da > 0 {
				cb[2-i] = dc[i] / da
			}
		}
		b := blendColor(mode, cb, cs)
		for i := 0; i < 3; i++ {
			oc[i] = sc[i]*(1-da) + dc[i]*(1-sa) + sa*da*b[2-i]
		}
		oa = sa + da - sa*da
	}
	a := uint32(clamp(oa, 0, 1)*255 + 0.5)
	out := a << 24
	for i := 0; i < 3; i++ {
		v := min(uint32(clamp(oc[i], 0, 1)*255+0.5), a)
		out |= v << (8 * i)
	}
	return out
}

// blendColor is B(Cb, Cs) from the Compositing and Blending spec, on
// unpremultiplied R, G, B.
func blendColor(mode BlendMode, cb, cs [3]float64) [3]float64 {
	var r [3]float64
	sep := func(f func(b, s float64) float64) [3]float64 {
		for i := range r {
			r[i] = f(cb[i], cs[i])
		}
		return r
	}
	hardLight := func(b, s float64) float64 {
		if s <= 0.5 {
			return b * 2 * s
		}
		return screen(b, 2*s-1)
	}
	switch mode {
	case Multiply:
		return sep(func(b, s float64) float64 { return b * s })
	case Screen:
		return sep(screen)
	case Overlay:
		return sep(func(b, s float64) float64 { return hardLight(s, b) })
	case Darken:
		return sep(math.Min)
	case Lighten:
		return sep(math.Max)
	case ColorDodge:
		return sep(func(b, s float64) float64 {
			switch {
			case b == 0:
				return 0
			case s >= 1:
				return 1
			}
			return min(1, b/(1-s))
		})
	case ColorBurn:
		return sep(func(b, s float64) float64 {
			switch {
			case b >= 1:
				return 1
			case s <= 0:
				return 0
			}
			return 1 - min(1, (1-b)/s)
		})
	case HardLight:
		return sep(hardLight)
	case SoftLight:
		return sep(func(b, s float64) float64 {
			if s <= 0.5 {
				return b - (1-2*s)*b*(1-b)
			}
			var d float64
			if b <= 0.25 {
				d = ((16*b-12)*b + 4) * b
			} else {
				d = math.Sqrt(b)
			}
			return b + (2*s-1)*(d-b)
		})
	case Difference:
		return sep(func(b, s float64) float64 { return math.Abs(b - s) })
	case Exclusion:
		return sep(func(b, s float64) float64 { return b + s - 2*b*s })
	case Hue:
		return setLum(setSat(cs, sat(cb)), lum(cb))
	case Saturation:
		return setLum(setSat(cb, sat(cs)), lum(cb))
	case ColorMode:
		return setLum(cs, lum(cb))
	case Luminosity:
		return setLum(cb, lum(cs))
	}
	return cs
}

func screen(b, s float64) float64 { return b + s - b*s }

func lum(c [3]float64) float64 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func clipColor(c [3]float64) [3]float64 {
	l := lum(c)
	n := min(c[0], c[1], c[2])
	x := max(c[0], c[1], c[2])
	for i := range c {
		if n < 0 {
			c[i] = l + (c[i]-l)*l/(l-n)
		}
		if x > 1 {
			c[i] = l + (c[i]-l)*(1-l)/(x-l)
		}
	}
	return c
}

func setLum(c [3]float64, l float64) [3]float64 {
	d := l - lum(c)
	for i := range c {
		c[i] += d
	}
	return clipColor(c)
}

func sat(c [3]float64) float64 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

func setSat(c [3]float64, s float64) [3]float64 {
	// Find the indices of the max, mid and min components.
	mx, md, mn := 0, 1, 2
	if c[mx] < c[md] {
		mx, md = md, mx
	}
	if c[md] < c[mn] {
		md, mn = mn, md
	}
	if c[mx] < c[md] {
		mx, md = md, mx
	}
	var r [3]float64
	if c[mx] > c[mn] {
		r[md] = (c[md] - c[mn]) * s / (c[mx] - c[mn])
		r[mx] = s
	}
	return r
}
