package gfx

import "testing"

// TestRoundJoinAtFlatEnd checks that a round join doesn't show past the
// flat end of a line, be it that of a curve or one near a corner.
func TestRoundJoinAtFlatEnd(t *testing.T) {
	for _, c := range []struct {
		name string
		p    *Path
	}{
		{"curve", NewPath().MoveTo(50, 60).CubicTo(50, 40, 60, 20, 90, 20)},
		{"corner", NewPath().MoveTo(50, 60).LineTo(50, 55).LineTo(52, 20)},
	} {
		s := NewSurface(100, 100)
		s.Stroke(c.p, StrokeStyle{Width: 30, Join: RoundJoin}, RGB(0, 0, 0))
		for x := range s.W {
			if a := s.Pix[62*s.Stride+x*4+3]; a != 0 {
				t.Errorf("%s: drawn below its end at %d,62 (%d)", c.name, x, a)
				break
			}
		}
		if a := s.Pix[57*s.Stride+50*4+3]; a != 255 {
			t.Errorf("%s: not drawn above its end (%d)", c.name, a)
		}
	}
	// The join itself is round, also where the line turns back.
	s := NewSurface(100, 100)
	s.Stroke(NewPath().MoveTo(10, 30).LineTo(50, 30).LineTo(50, 90), StrokeStyle{Width: 20, Join: RoundJoin}, RGB(0, 0, 0))
	s.Stroke(NewPath().MoveTo(10, 80).LineTo(30, 80).LineTo(10, 80), StrokeStyle{Width: 10, Join: RoundJoin}, RGB(0, 0, 0))
	for _, q := range []struct{ x, y, want int }{{56, 23, 255}, {59, 21, 0}, {33, 80, 255}, {34, 76, 0}, {36, 80, 0}} {
		if a := int(s.Pix[q.y*s.Stride+q.x*4+3]); a != q.want {
			t.Errorf("pixel %d,%d is %d, want %d", q.x, q.y, a, q.want)
		}
	}
}
