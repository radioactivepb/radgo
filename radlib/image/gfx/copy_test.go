package gfx

import "testing"

func TestCopyFrom(t *testing.T) {
	fill := func(s *Surface) {
		for y := 0; y < s.H; y++ {
			for x := 0; x < s.W; x++ {
				i := y*s.Stride + x*4
				s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3] = byte(x), byte(y), 7, 255
			}
		}
	}
	// Within one surface, in every direction, against a copy from a
	// separate source.
	for _, d := range [][2]int{{0, 3}, {0, -3}, {2, 0}, {-2, 0}, {3, 3}, {-3, 2}, {0, 0}} {
		s, ref, src := NewSurface(20, 16), NewSurface(20, 16), NewSurface(20, 16)
		fill(s)
		fill(ref)
		fill(src)
		s.CopyFrom(s, 4, 4, 10, 8, 4+d[0], 4+d[1])
		ref.CopyFrom(src, 4, 4, 10, 8, 4+d[0], 4+d[1])
		for i := range s.Pix {
			if s.Pix[i] != ref.Pix[i] {
				t.Fatalf("shift %v: byte %d differs", d, i)
			}
		}
		// The moved block holds the source pixels.
		if i := (4+d[1])*s.Stride + (4+d[0])*4; s.Pix[i] != 4 || s.Pix[i+1] != 4 {
			t.Errorf("shift %v: corner %v", d, s.Pix[i:i+4])
		}
	}
	// Clipping on every side.
	s, src := NewSurface(10, 10), NewSurface(10, 10)
	fill(src)
	// src's (-5, -5) goes to (-2, 3), so src (0, 0) lands at (3, 8).
	s.CopyFrom(src, -5, -5, 30, 30, -2, 3)
	if i := 9*s.Stride + 4*4; s.Pix[i] != 1 || s.Pix[i+1] != 1 {
		t.Errorf("clipped copy: %v at (4, 9), want src (1, 1)", s.Pix[i:i+4])
	}
	if i := 9*s.Stride + 2*4; s.Pix[i+3] != 0 {
		t.Errorf("wrote left of the copied rectangle: %v", s.Pix[i:i+4])
	}
}
