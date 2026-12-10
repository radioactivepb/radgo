package gfx

import (
	"encoding/binary"
	"image"
)

// clipMask is the coverage of a path clip over box; pixels outside box
// are clipped away. Masks are never changed once made, so saved states
// share them.
type clipMask struct {
	box image.Rectangle
	pix []uint8 // box.Dx() per row
}

func (m *clipMask) row(y int) []uint8 {
	w := m.box.Dx()
	i := (y - m.box.Min.Y) * w
	return m.pix[i : i+w]
}

// ClipPath intersects the clip with the inside of p (by its fill rule),
// transformed by the current transform. Edges are anti-aliased: a pixel
// half inside gets half of what is drawn on it. An empty path clips
// everything. A path that covers whole pixels, such as a rectangle on
// pixel edges, costs no more than ClipRect.
func (s *Surface) ClipPath(p *Path) {
	if p == nil || p.Empty() {
		s.st.clip, s.st.cm = image.Rectangle{}, nil
		return
	}
	polys := p.flatten(s.st.xf, s.tol())
	all, ok := polyBounds(polys)
	box := all.Intersect(s.st.clip)
	if !ok || box.Empty() {
		s.st.clip, s.st.cm = image.Rectangle{}, nil
		return
	}
	m := &clipMask{box: box, pix: make([]uint8, box.Dx()*box.Dy())}
	// As in fillPolys: the whole width on the surface, so the mask does
	// not depend on the clip it is made under.
	s.ras.reset(all.Intersect(s.Bounds()), box)
	for _, pl := range polys {
		s.ras.addPoly(pl.pts)
	}
	s.ras.render(nil, p.Rule, clipWriter{m})
	if old := s.st.cm; old != nil {
		for y := box.Min.Y; y < box.Max.Y; y++ {
			dst := m.row(y)
			src := old.row(y)[box.Min.X-old.box.Min.X:]
			for i := range dst {
				dst[i] = mul255(dst[i], src[i])
			}
		}
	}
	// Shrink to what is covered, and drop the mask if it is all opaque.
	tight := image.Rectangle{}
	full := true
	for y := box.Min.Y; y < box.Max.Y; y++ {
		r := m.row(y)
		a, b := 0, len(r)
		for a < b && r[a] == 0 {
			a++
		}
		for b > a && r[b-1] == 0 {
			b--
		}
		if a == b {
			continue
		}
		tight = tight.Union(image.Rect(box.Min.X+a, y, box.Min.X+b, y+1))
	}
	if tight.Empty() {
		s.st.clip, s.st.cm = image.Rectangle{}, nil
		return
	}
	for y := tight.Min.Y; y < tight.Max.Y && full; y++ {
		for _, v := range m.row(y)[tight.Min.X-box.Min.X : tight.Max.X-box.Min.X] {
			if v != 255 {
				full = false
				break
			}
		}
	}
	s.st.clip = tight
	if full {
		s.st.cm = nil
		return
	}
	if tight != box {
		c := &clipMask{box: tight, pix: make([]uint8, tight.Dx()*tight.Dy())}
		for y := tight.Min.Y; y < tight.Max.Y; y++ {
			copy(c.row(y), m.row(y)[tight.Min.X-box.Min.X:])
		}
		m = c
	}
	s.st.cm = m
}

// clipWriter stores coverage into a clip mask.
type clipWriter struct{ m *clipMask }

func (w clipWriter) span(_ *Surface, x, y int, cov []uint8) {
	copy(w.m.row(y)[x-w.m.box.Min.X:], cov)
}

// wrap makes pt also apply the path clip and the alpha, if any.
func (s *Surface) wrap(pt painter) painter { return s.wrapAlpha(pt, true) }

func (s *Surface) wrapAlpha(pt painter, alpha bool) painter {
	a := uint8(255)
	if alpha {
		a = 255 - s.st.fade
	}
	if pt == nil || (s.st.cm == nil && a == 255) {
		return pt
	}
	s.mp.pt, s.mp.m, s.mp.a = pt, s.st.cm, a
	return &s.mp
}

// maskedPainter multiplies coverage by a clip mask (if m is set) and an
// alpha before painting.
type maskedPainter struct {
	pt  painter
	m   *clipMask
	a   uint8
	buf []uint8
}

func (p *maskedPainter) span(s *Surface, x, y int, cov []uint8) {
	if p.m == nil {
		if cap(p.buf) < len(cov) {
			p.buf = make([]uint8, len(cov))
		}
		buf := p.buf[:len(cov)]
		for j, k := range cov {
			buf[j] = mul255(k, p.a)
		}
		p.pt.span(s, x, y, buf)
		return
	}
	b := p.m.box
	if y < b.Min.Y || y >= b.Max.Y {
		return
	}
	// Spans lie inside the clip, which lies inside the mask; trim anyway.
	if x < b.Min.X {
		if x+len(cov) <= b.Min.X {
			return
		}
		cov = cov[b.Min.X-x:]
		x = b.Min.X
	}
	if x+len(cov) > b.Max.X {
		if x >= b.Max.X {
			return
		}
		cov = cov[:b.Max.X-x]
	}
	if cap(p.buf) < len(cov) {
		p.buf = make([]uint8, len(cov))
	}
	buf := p.buf[:len(cov)]
	row := p.m.row(y)[x-b.Min.X:]
	for j, k := range cov {
		buf[j] = mul255(mul255(k, row[j]), p.a)
	}
	lo, hi := 0, len(buf)
	for lo < hi && buf[lo] == 0 {
		lo++
	}
	for hi > lo && buf[hi-1] == 0 {
		hi--
	}
	if lo < hi {
		p.pt.span(s, x+lo, y, buf[lo:hi])
	}
}

// paintBox paints whole pixels of b (inside the clip) through pt, the
// path clip and, if alpha is set, the alpha.
func (s *Surface) paintBox(b image.Rectangle, pt painter, alpha bool) {
	pt = s.wrapAlpha(pt, alpha)
	if cap(s.ras.cov) < b.Dx() {
		s.ras.cov = make([]uint8, b.Dx())
	}
	full := s.ras.cov[:b.Dx()]
	for i := range full {
		full[i] = 255
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		pt.span(s, b.Min.X, y, full)
	}
}

// replacePainter replaces pixels with a colour, in proportion to
// coverage: what Clear does under a path clip.
type replacePainter struct{ c pixel }

func (p replacePainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	c := p.c
	src := uint32(c.b) | uint32(c.g)<<8 | uint32(c.r)<<16 | uint32(c.a)<<24
	for j, k := range cov {
		d := px[j*4 : j*4+4 : j*4+4]
		switch k {
		case 0:
		case 255:
			binary.LittleEndian.PutUint32(d, src)
		default:
			binary.LittleEndian.PutUint32(d, scale32(src, uint32(k))+scale32(binary.LittleEndian.Uint32(d), 255-uint32(k)))
		}
	}
}
