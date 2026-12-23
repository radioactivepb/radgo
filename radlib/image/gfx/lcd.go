package gfx

import "encoding/binary"

// drawLCD draws an LCD mask (Mask.LCD).
func (s *Surface) drawLCD(m *Mask, x, y int, paint Paint) {
	c, ok := paint.(Color)
	if !ok {
		s.drawMask(m.grey(), x, y, paint)
		return
	}
	box, ok := maskBox(m, x, y)
	if !ok {
		return
	}
	dst := box.Intersect(s.st.clip)
	if dst.Empty() {
		return
	}
	src := c.premul()
	lp := &lcdPainter{c: src, m: m, x: box.Min.X, y: box.Min.Y}
	pt := s.wrap(lp)
	if len(s.lcdFull) < dst.Dx() {
		s.lcdFull = make([]uint8, dst.Dx())
		for i := range s.lcdFull {
			s.lcdFull[i] = 255
		}
	}
	for py := dst.Min.Y; py < dst.Max.Y; py++ {
		pt.span(s, dst.Min.X, py, s.lcdFull[:dst.Dx()])
	}
}

// grey returns m as an ordinary mask, each pixel the mean of its three
// coverages.
func (m *Mask) grey() *Mask {
	g := &Mask{Pix: make([]uint8, m.W*m.H), Stride: m.W, W: m.W, H: m.H, X: m.X, Y: m.Y}
	for y := range m.H {
		row := m.Pix[y*m.Stride:]
		for x := range m.W {
			g.Pix[y*m.W+x] = mean3(row[3*x], row[3*x+1], row[3*x+2])
		}
	}
	return g
}

func mean3(a, b, c uint8) uint8 { return uint8((uint(a) + uint(b) + uint(c) + 1) / 3) }

// lcdPainter paints a colour through an LCD mask with its first pixel at
// (x, y). The coverage it is given is the clip's and the alpha's.
type lcdPainter struct {
	c    pixel
	m    *Mask
	x, y int
}

func (p *lcdPainter) span(s *Surface, x, y int, cov []uint8) {
	px := s.row(x, y, len(cov))
	row := p.m.Pix[(y-p.y)*p.m.Stride+3*(x-p.x):]
	c := p.c
	src := uint32(c.b) | uint32(c.g)<<8 | uint32(c.r)<<16 | uint32(c.a)<<24
	ch := func(d, v, k uint8) uint8 { return mul255(v, k) + mul255(d, 255-mul255(c.a, k)) }
	for j, k := range cov {
		r, g, b := row[3*j], row[3*j+1], row[3*j+2]
		if k == 0 || r|g|b == 0 {
			continue
		}
		d := px[j*4 : j*4+4 : j*4+4]
		if d[3] != 255 {
			sv := scale32(src, uint32(mul255(mean3(r, g, b), k)))
			binary.LittleEndian.PutUint32(d, over32(binary.LittleEndian.Uint32(d), sv))
			continue
		}
		d[0] = ch(d[0], c.b, mul255(b, k))
		d[1] = ch(d[1], c.g, mul255(g, k))
		d[2] = ch(d[2], c.r, mul255(r, k))
	}
}
