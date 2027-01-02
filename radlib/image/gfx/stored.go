package gfx

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/internal/stored"
)

func init() {
	stored.Opaque = func(s any, x, y, w, h float64) (stored.Pixels, bool) {
		return s.(*Surface).storesOpaque(Rect{X: x, Y: y, W: w, H: h})
	}
}

// storesOpaque is stored.Opaque.
func (s *Surface) storesOpaque(dst Rect) (stored.Pixels, bool) {
	m := s.st.xf
	if m.B != 0 || m.C != 0 || !(m.A > 0 && m.D > 0) || dst.Empty() || s.st.cm != nil || s.st.fade != 0 || s.st.mode != SrcOver {
		return stored.Pixels{}, false
	}
	// Sizes that were divided by a scale don't come back as whole numbers. An
	// edge this near to one covers its pixels fully all the same.
	const near, most = 1e-6, 1 << 30
	var at [4]int
	for i, v := range [4]float64{m.A*dst.X + m.E, m.D*dst.Y + m.F, m.A*(dst.X+dst.W) + m.E, m.D*(dst.Y+dst.H) + m.F} {
		r := math.Round(v)
		if !(math.Abs(v-r) <= near && math.Abs(r) <= most) {
			return stored.Pixels{}, false
		}
		at[i] = int(r)
	}
	p := stored.Pixels{At: image.Rect(at[0], at[1], at[2], at[3])}
	p.Visible = p.At.Intersect(s.st.clip).Intersect(s.bounds())
	if p.Visible.Empty() {
		return p, true
	}
	v := p.Visible
	if l := s.layer; l != nil {
		p.Stride = l.stride
		p.Pix = l.pix[(v.Min.Y-l.box.Min.Y)*l.stride+(v.Min.X-l.box.Min.X)*4:]
		return p, true
	}
	if !s.whole() {
		return stored.Pixels{}, false
	}
	s.frozen = 0
	p.Stride = s.Stride
	p.Pix = s.Pix[v.Min.Y*s.Stride+v.Min.X*4:]
	return p, true
}
