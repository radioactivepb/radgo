package gfx

import (
	"encoding/binary"
	"math"
	"testing"
)

// FuzzDraw builds a path, a transform and a stroke style from arbitrary
// bytes, including infinities, NaNs and huge coordinates, and draws them.
// Nothing may panic, hang or write outside the surface.
func FuzzDraw(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})
	f.Add([]byte("\x01\xff\xff\xff\x7f\x02\x00\x00\x80\x7f\x03\x00\x00\xc0\x7f\x04\x05\x06"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 400 {
			b = b[:400]
		}
		num := func() float64 {
			if len(b) < 2 {
				return 1
			}
			kind, v := b[0], float64(int8(b[1]))
			b = b[2:]
			switch kind % 12 {
			case 0:
				return math.NaN()
			case 1:
				return math.Inf(1)
			case 2:
				return math.Inf(-1)
			case 3:
				return v * 1e300
			case 4:
				return v * 1e9
			case 5:
				return v * 1e-9
			case 6:
				return v / 16
			}
			return v
		}
		var p Path
		for len(b) > 0 {
			op := b[0]
			b = b[1:]
			switch op % 9 {
			case 0:
				p.MoveTo(num(), num())
			case 1:
				p.LineTo(num(), num())
			case 2:
				p.QuadTo(num(), num(), num(), num())
			case 3:
				p.CubicTo(num(), num(), num(), num(), num(), num())
			case 4:
				p.Close()
			case 5:
				p.Rect(Rect{num(), num(), num(), num()})
			case 6:
				p.RoundRect(Rect{num(), num(), num(), num()}, num())
			case 7:
				p.Arc(num(), num(), num(), num(), num())
			case 8:
				p.Ellipse(num(), num(), num(), num())
			}
			if len(b) > 0 && b[0] == 0xee {
				break
			}
		}
		var tail [8]byte
		copy(tail[:], b)
		sel := binary.LittleEndian.Uint64(tail[:])
		s := NewSurface(40, 30)
		if sel&1 != 0 {
			s.SetTransform(Affine{num(), num(), num(), num(), num(), num()})
		}
		if sel&2 != 0 {
			s.ClipRect(Rect{num(), num(), num(), num()})
		}
		if sel&4 != 0 {
			p.Rule = EvenOdd
		}
		c := RGBA(200, 100, 50, uint8(sel>>8))
		s.Fill(&p, c)
		s.Stroke(&p, StrokeStyle{Width: num(), Join: Join(sel >> 16 % 3), Cap: Cap(sel >> 18 % 3), MiterLimit: num()}, c)
		s.FillRect(Rect{num(), num(), num(), num()}, c)
		if m := RasterizeMask(&p, s.Transform(), num()); m != nil {
			s.DrawMask(m, int(int8(sel>>24)), int(int8(sel>>32)), c)
			s.DrawMask(m, math.MaxInt32, math.MinInt32, c)
		}
		p.Bounds()
		src := NewSurface(3, 2)
		s.DrawImage(src, Rect{num(), num(), num(), num()})
	})
}
