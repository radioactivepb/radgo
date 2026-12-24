package gfx

import (
	"bytes"
	"math"
	"testing"
)

func TestSteps(t *testing.T) {
	f := Filter{Blur(0), Invert(1), Blur(4), DropShadow(Pt(2.5, -3.4), 6, Transparent), Sepia(math.NaN())}
	steps, reach := f.Steps()
	if len(steps) != 3 || steps[0].Matrix == nil || steps[1].Sigma != 4 || !steps[2].Shadow || steps[2].Sigma != 3 {
		t.Fatalf("%+v", steps)
	}
	if s := steps[2]; s.Offset.X != 3 || s.Offset.Y != -3 {
		t.Errorf("offset %v", s.Offset)
	}
	if want := steps[1].Pad + steps[2].Pad + 4; reach != want {
		t.Errorf("reach %d, want %d", reach, want)
	}
}

// A sigma whose square is zero blurs nothing, and makes no weights of 0/0.
func TestTinyBlur(t *testing.T) {
	const tiny = 1e-200
	if steps, _ := (Filter{Blur(tiny), DropShadow(Pt(1, 1), tiny, Color{})}).Steps(); len(steps) != 1 || steps[0].Sigma != 0 {
		t.Errorf("%+v", steps)
	}
	draw := func(blur float64) []byte {
		s := NewSurface(20, 20)
		p := new(Path).Circle(9, 9, 5)
		s.Fill(p, RGB(200, 0, 0))
		s.DrawShadow(p, Pt(3, 3), blur, RGB(0, 0, 200))
		s.Blur(s.Bounds(), blur)
		s.BackdropFilter(p, Filter{Blur(blur), DropShadow(Pt(1, 1), blur, RGB(0, 200, 0))})
		m := BlurMask(RasterizeMask(p, Identity, 0), blur)
		return append(s.Pix, m.Pix...)
	}
	if !bytes.Equal(draw(tiny), draw(0)) {
		t.Error("a tiny blur changes pixels")
	}
}
