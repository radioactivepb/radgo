package gfx

import (
	"image"
	"math"
	"runtime"
)

// DrawImage draws all of src scaled into dst, given in user coordinates,
// with source-over blending. When the result lands on whole device pixels
// at 1:1 scale the pixels are copied directly; otherwise they are sampled
// with bilinear filtering and the edges are anti-aliased.
//
// A large picture is drawn on several cores at once.
func (s *Surface) DrawImage(src *Surface, dst Rect) {
	s.drawImage(src, dst, ResampleBilinear)
}

func (s *Surface) drawImage(src *Surface, dst Rect, r Resample) {
	if src == nil || src.W == 0 || src.H == 0 || dst.Empty() {
		return
	}
	// srcFromUser maps user space onto src pixel space.
	srcFromUser := Translate(-dst.X, -dst.Y).Then(Scale(float64(src.W)/dst.W, float64(src.H)/dst.H))
	inv, ok := s.st.xf.Invert()
	if !ok {
		return
	}
	m := inv.Then(srcFromUser) // device -> src
	if m.A == 1 && m.D == 1 && m.B == 0 && m.C == 0 && isInt(m.E) && isInt(m.F) && s.st.cm == nil && s.st.fade == 0 && s.st.mode == SrcOver {
		s.blit(src, -toInt(m.E), -toInt(m.F))
		return
	}
	var p Path
	polys := p.Rect(dst).flatten(s.st.xf, s.tol())
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	if r == ResampleArea || r == ResampleCatmullRom {
		pt := newResamplePainter(src, m, r)
		s.compose(box, func() { s.fillPolys(polys, NonZero, pt) })
		return
	}
	s.compose(box, func() { s.drawSampled(src, m, polys) })
}

// blit composites src with its top-left corner at device pixel (x, y).
func (s *Surface) blit(src *Surface, x, y int) {
	r := image.Rect(x, y, x+src.W, y+src.H).Intersect(s.st.clip)
	if r.Empty() {
		return
	}
	apart := s.apart(src)
	if apart && r.Dx()*r.Dy() >= bandedCopy && s.whole() && src.whole() && runtime.GOMAXPROCS(0) > 1 {
		if s.layer == nil && s.frozen != 0 {
			s.frozen = 0 // before the goroutines, which would all do it
		}
		inBands(r.Min.Y, r.Max.Y, func(take func() (int, int, bool)) {
			for y0, y1, ok := take(); ok; y0, y1, ok = take() {
				s.blitRows(src, x, y, image.Rect(r.Min.X, y0, r.Max.X, y1), true)
			}
		})
		return
	}
	s.blitRows(src, x, y, r, apart)
}

// imagePainter samples src bilinearly through m (device to src pixels).
type imagePainter struct {
	src *Surface
	m   Affine
}

func (p *imagePainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	cy := float64(y) + 0.5
	for j, k := range cov {
		if k == 0 {
			continue
		}
		cx := float64(x+j) + 0.5
		u := p.m.A*cx + p.m.C*cy + p.m.E
		v := p.m.B*cx + p.m.D*cy + p.m.F
		c := p.src.sample(u, v)
		if k != 255 {
			c = pixel{mul255(c.b, k), mul255(c.g, k), mul255(c.r, k), mul255(c.a, k)}
		}
		blendOver(px[j*4:j*4+4:j*4+4], c)
	}
}

// sample returns the bilinearly filtered color at (u, v) in pixel space,
// clamping to the edge pixels.
func (s *Surface) sample(u, v float64) pixel {
	u -= 0.5
	v -= 0.5
	fx, fy := math.Floor(u), math.Floor(v)
	tx, ty := u-fx, v-fy
	x0, y0 := clampInt(toInt(fx), 0, s.W-1), clampInt(toInt(fy), 0, s.H-1)
	x1, y1 := clampInt(toInt(fx)+1, 0, s.W-1), clampInt(toInt(fy)+1, 0, s.H-1)
	wx1 := uint32(tx*256 + 0.5)
	wy1 := uint32(ty*256 + 0.5)
	wx0, wy0 := 256-wx1, 256-wy1
	a := s.Pix[y0*s.Stride+x0*4:]
	b := s.Pix[y0*s.Stride+x1*4:]
	c := s.Pix[y1*s.Stride+x0*4:]
	d := s.Pix[y1*s.Stride+x1*4:]
	var out [4]uint8
	for k := 0; k < 4; k++ {
		top := uint32(a[k])*wx0 + uint32(b[k])*wx1
		bot := uint32(c[k])*wx0 + uint32(d[k])*wx1
		out[k] = uint8((top*wy0 + bot*wy1 + 1<<15) >> 16)
	}
	return pixel{out[0], out[1], out[2], out[3]}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
