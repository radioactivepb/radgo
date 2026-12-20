package gfx

import (
	"fmt"
	"image"
	"testing"
)

// TestEmptyAndTransparentShapes checks one rule across Fill, DrawMask and
// DrawShadow in every blend mode, clipped or not (issue #56):
//   - a shape with no geometry (nil or empty path, a path with no segment,
//     a nil mask or one with no width or no height) draws nothing at all;
//   - a shape with geometry is composed even when it paints nothing
//     visible (a transparent colour, out of reach of the clip), so the
//     unbounded modes clear the clip, and the bounded ones change nothing.
//
// Clip invariance holds for every case: drawn under clip C, the surface
// equals the unclipped result inside C and is untouched outside it.
func TestEmptyAndTransparentShapes(t *testing.T) {
	bg := RGBA(200, 40, 90, 200)
	clear := Color{}
	tri := func() *Path { return NewPath().MoveTo(6, 4).LineTo(30, 10).LineTo(12, 28).Close() }
	triMask := RasterizeMask(tri(), Identity, 0)
	moveOnly := NewPath().MoveTo(5, 5)
	empty := map[string]func(s *Surface){
		"fill nil":             func(s *Surface) { s.Fill(nil, RGB(0, 0, 0)) },
		"fill empty":           func(s *Surface) { s.Fill(NewPath(), RGB(0, 0, 0)) },
		"fill move only":       func(s *Surface) { s.Fill(moveOnly, RGB(0, 0, 0)) },
		"mask nil":             func(s *Surface) { s.DrawMask(nil, 3, 3, RGB(0, 0, 0)) },
		"mask W=0":             func(s *Surface) { s.DrawMask(&Mask{H: 3}, 3, 3, RGB(0, 0, 0)) },
		"mask H=0":             func(s *Surface) { s.DrawMask(&Mask{W: 3, Stride: 3}, 3, 3, RGB(0, 0, 0)) },
		"mask W<0":             func(s *Surface) { s.DrawMask(&Mask{W: -2, H: 3}, 3, 3, RGB(0, 0, 0)) },
		"mask H=0 far":         func(s *Surface) { s.DrawMask(&Mask{W: 3, Stride: 3}, 1<<30, 3, RGB(0, 0, 0)) },
		"shadow nil":           func(s *Surface) { s.DrawShadow(nil, Pt(2, 2), 4, RGB(0, 0, 0)) },
		"shadow empty":         func(s *Surface) { s.DrawShadow(NewPath(), Pt(2, 2), 4, RGB(0, 0, 0)) },
		"shadow move only":     func(s *Surface) { s.DrawShadow(moveOnly, Pt(2, 2), 4, RGB(0, 0, 0)) },
		"shadow empty clear":   func(s *Surface) { s.DrawShadow(NewPath(), Pt(2, 2), 4, clear) },
		"shadow move clear":    func(s *Surface) { s.DrawShadow(moveOnly, Pt(0, 0), 0, clear) },
		"mask nil clear paint": func(s *Surface) { s.DrawMask(nil, 0, 0, clear) },
	}
	transparent := map[string]func(s *Surface){
		"fill":             func(s *Surface) { s.Fill(tri(), clear) },
		"fill far":         func(s *Surface) { s.Fill(NewPath().Rect(Rect{500, 500, 10, 10}), clear) },
		"mask":             func(s *Surface) { s.DrawMask(triMask, 0, 0, clear) },
		"mask far":         func(s *Surface) { s.DrawMask(triMask, 1<<30, 0, clear) },
		"mask zeros":       func(s *Surface) { s.DrawMask(&Mask{W: 4, H: 4, Stride: 4, Pix: make([]uint8, 16)}, 8, 8, RGB(0, 0, 0)) },
		"shadow":           func(s *Surface) { s.DrawShadow(tri(), Pt(0, 0), 0, clear) },
		"shadow blurred":   func(s *Surface) { s.DrawShadow(tri(), Pt(3, 2), 6, clear) },
		"shadow far":       func(s *Surface) { s.DrawShadow(tri(), Pt(400, 400), 4, clear) },
		"shadow far black": func(s *Surface) { s.DrawShadow(tri(), Pt(400, 400), 4, RGB(0, 0, 0)) },
		"shadow alpha 0":   func(s *Surface) { s.DrawShadow(tri(), Pt(1, 1), 2, RGBA(255, 255, 255, 0)) },
	}
	clips := []image.Rectangle{{}, image.Rect(4, 6, 20, 17), image.Rect(30, 30, 40, 40)}
	run := func(mode BlendMode, alpha float64, clip image.Rectangle, draw func(s *Surface)) *Surface {
		s := NewSurface(40, 32)
		s.Clear(bg)
		if !clip.Empty() {
			s.ClipRect(Rect{float64(clip.Min.X), float64(clip.Min.Y), float64(clip.Dx()), float64(clip.Dy())})
		}
		s.SetAlpha(alpha)
		s.SetBlendMode(mode)
		draw(s)
		return s
	}
	untouched := run(SrcOver, 1, image.Rectangle{}, func(*Surface) {})
	cleared := NewSurface(40, 32)
	for mode := SrcOver; mode <= Luminosity; mode++ {
		for _, alpha := range []float64{1, 0.5} {
			check := func(kind, name string, draw func(s *Surface), want *Surface) {
				full := run(mode, alpha, image.Rectangle{}, draw)
				if d := diffSurface(full, want); d != "" {
					t.Errorf("%s %q mode %d alpha %v: %s", kind, name, mode, alpha, d)
				}
				for _, c := range clips[1:] {
					part := run(mode, alpha, c, draw)
					if d := diffClipped(full, part, c, bg); d != "" {
						t.Errorf("%s %q mode %d alpha %v clip %v: %s", kind, name, mode, alpha, c, d)
					}
				}
			}
			for name, draw := range empty {
				check("empty", name, draw, untouched)
			}
			want := untouched
			if mode.unbounded() {
				want = cleared
			}
			for name, draw := range transparent {
				check("transparent", name, draw, want)
			}
		}
	}
}

func diffSurface(got, want *Surface) string {
	for y := 0; y < got.H; y++ {
		for x := 0; x < got.W; x++ {
			if g, w := got.Pixel(x, y), want.Pixel(x, y); g != w {
				return fmt.Sprintf("pixel (%d,%d) = %v, want %v", x, y, g, w)
			}
		}
	}
	return ""
}
