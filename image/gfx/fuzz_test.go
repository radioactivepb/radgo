package gfx

import (
	"encoding/binary"
	"image"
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
		if sel&8 != 0 {
			s.ClipPath(&p)
		}
		if sel&16 != 0 {
			s.SetAlpha(num())
		}
		if sel&32 != 0 {
			s.SaveLayer(num(), BlendMode(sel>>8))
		}
		if sel&64 != 0 {
			s.SaveFilterLayer(num(), BlendMode(sel>>8), Filter{Blur(num()), HueRotate(num()), DropShadow(Pt(num(), num()), num(), RGB(1, 2, 3)), Contrast(num())})
			s.ResetClip()
		}
		s.SetBlendMode(BlendMode(sel >> 26 % 27))
		var c Paint = RGBA(200, 100, 50, uint8(sel>>8))
		stops := []Stop{{num(), RGBA(1, 2, 3, uint8(sel>>40))}, {num(), RGB(200, 0, 9)}}
		switch sel >> 48 % 5 {
		case 1:
			c = LinearGradient{Start: Pt(num(), num()), End: Pt(num(), num()), Stops: stops, Spread: Spread(sel >> 56 % 3)}
		case 2:
			c = RadialGradient{C0: Pt(num(), num()), R0: num(), C1: Pt(num(), num()), R1: num(), Stops: stops, Spread: Spread(sel >> 56 % 3)}
		case 3:
			c = ConicGradient{Center: Pt(num(), num()), Angle: num(), Stops: stops}
		case 4:
			img := NewSurface(3, 2)
			img.Clear(RGB(1, 2, 3))
			c = Pattern{Image: img, Transform: Affine{num(), num(), num(), num(), num(), num()}, RepeatX: sel>>56&1 != 0, RepeatY: sel>>57&1 != 0, Nearest: sel>>58&1 != 0}
		}
		s.Fill(&p, c)
		s.Stroke(&p, StrokeStyle{Width: num(), Join: Join(sel >> 16 % 3), Cap: Cap(sel >> 18 % 3), MiterLimit: num(), Dash: []float64{num(), num(), num()}[:sel>>60%4], DashOffset: num()}, c)
		s.FillRect(Rect{num(), num(), num(), num()}, c)
		if m := RasterizeMask(&p, s.Transform(), num()); m != nil {
			s.DrawMask(m, int(int8(sel>>24)), int(int8(sel>>32)), c)
			s.DrawMask(m, math.MaxInt32, math.MinInt32, c)
		}
		// A Rasterizer reused within the input: the first mask's buffers
		// must not leak into the clipped one, which is the first mask cut
		// to the clip (RasterizeMaskClip is clip-invariant).
		var z Rasterizer
		var buf Mask
		tol := num()
		full := z.Rasterize(&buf, &p, s.Transform(), tol)
		clip := image.Rect(int(int8(sel>>8)), int(int8(sel>>16)), int(int8(sel>>24)), int(int8(sel>>32)))
		want := cropMask(full, clip) // a copy: buf is reused below
		m := z.RasterizeClip(&buf, &p, s.Transform(), tol, clip)
		if m != nil {
			if !image.Rect(m.X, m.Y, m.X+m.W, m.Y+m.H).In(clip) || len(m.Pix) != m.W*m.H {
				t.Fatalf("clipped mask %dx%d at (%d,%d) outside clip %v", m.W, m.H, m.X, m.Y, clip)
			}
			s.DrawMask(m, 0, 0, c)
		}
		if full != nil && !sameMask(m, want) {
			t.Fatalf("clipped mask %s, want RasterizeMask's cut to %v: %s", maskString(m), clip, maskString(want))
		}
		s.DrawShadow(&p, Pt(num(), num()), num(), RGBA(1, 2, 3, uint8(sel)))
		s.Blur(image.Rect(int(int8(sel>>8)), int(int8(sel>>16)), int(int8(sel>>24)), int(int8(sel>>32))), num())
		s.BackdropFilter(&p, Filter{Saturate(num()), Blur(num()), DropShadow(Pt(num(), num()), num(), RGBA(1, 2, 3, uint8(sel)))})
		s.Restore()
		s.Restore()
		p.Bounds()
		src := NewSurface(3, 2)
		s.DrawImage(src, Rect{num(), num(), num(), num()})
		src.Clear(RGBA(9, 8, 7, 200))
		s.DrawImageResampled(src, Rect{num(), num(), num(), num()}, Resample(sel>>62))
	})
}
