package gfx

import "testing"

// Pointers to paints draw like the values.
func TestPaintPointers(t *testing.T) {
	g := LinearGradient{End: Point{X: 10}, Stops: []Stop{{0, RGB(255, 0, 0)}, {1, RGB(0, 0, 255)}}}
	c := RGB(0, 200, 0)
	for _, p := range []Paint{&g, &c} {
		s := NewSurface(10, 10)
		s.Fill(NewPath().Rect(Rect{W: 10, H: 10}), p)
		if s.Pix[5*s.Stride+5*4+3] != 255 {
			t.Errorf("%T painted nothing", p)
		}
	}
}
