package gfx

import (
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
}

// RasterizeMask fills p, transformed by m, into a mask that covers exactly
// the pixels it touches. The path's coordinates after m are device pixels
// relative to the mask origin. tol is the curve flattening tolerance in
// pixels (0 means DefaultTolerance). It returns nil when nothing is
// covered.
func RasterizeMask(p *Path, m Affine, tol float64) *Mask {
	if p == nil || p.Empty() {
		return nil
	}
	if tol <= 0 {
		tol = DefaultTolerance
	}
	polys := p.flatten(m, tol)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, pl := range polys {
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
	if !(x0 < x1 && y0 < y1) || x1-x0 > 1<<14 || y1-y0 > 1<<14 {
		return nil
	}
	box := image.Rect(toInt(math.Floor(x0)), toInt(math.Floor(y0)), toInt(math.Ceil(x1)), toInt(math.Ceil(y1)))
	mk := &Mask{W: box.Dx(), H: box.Dy(), Stride: box.Dx(), X: box.Min.X, Y: box.Min.Y}
	mk.Pix = make([]uint8, mk.Stride*mk.H)
	var r rasterizer
	r.reset(box)
	for _, pl := range polys {
		r.addPoly(pl.pts)
	}
	r.render(nil, p.Rule, maskPainter{mk})
	return mk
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
func (s *Surface) DrawMask(m *Mask, x, y int, paint Paint) {
	if m == nil || m.W == 0 {
		return
	}
	box := image.Rect(x+m.X, y+m.Y, x+m.X+m.W, y+m.Y+m.H)
	s.compose(box, func() { s.drawMask(m, x, y, paint) })
}

func (s *Surface) drawMask(m *Mask, x, y int, paint Paint) {
	pt := s.wrap(s.painterFor(paint))
	if pt == nil {
		return
	}
	dst := image.Rect(x+m.X, y+m.Y, x+m.X+m.W, y+m.Y+m.H).Intersect(s.st.clip)
	if dst.Empty() {
		return
	}
	ox, oy := x+m.X, y+m.Y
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
