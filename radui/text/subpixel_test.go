package text

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TestSubpixelMask checks the filter on bars whose coverage is known.
func TestSubpixelMask(t *testing.T) {
	bar := func(x0, x1 float64) *gfx.Path { return gfx.NewPath().Rect(gfx.Rect{X: x0, Y: 2, W: x1 - x0, H: 3}) }
	for _, x := range []float64{-7, 0, 5} {
		m := subpixelMask(bar(x, x+4), false, false)
		if !m.LCD || m.Y != 2 || m.H != 3 || m.X != int(x)-1 || m.W != 6 {
			t.Fatalf("bar at %v: mask %+v", x, m)
		}
		// Two subpixels of the pixel before get some coverage, the middle
		// all of it, and the end mirrors the start.
		want := []uint8{0, 7, 84, 170, 247, 255, 255, 255, 255, 255, 255, 255, 255, 247, 170, 84, 7, 0}
		for i, w := range want {
			if g := int(m.Pix[i]); g < int(w)-1 || g > int(w)+1 {
				t.Errorf("bar at %v: subpixel %d is %d, want %d", x, i, g, w)
			}
		}
	}
	// The light filter reaches one subpixel less, and the Renderer keeps
	// masks of both apart.
	light := subpixelMask(bar(0, 4), false, true)
	for i, w := range []uint8{0, 85, 171, 255, 255} {
		if g := int(light.Pix[1+i]); i == 0 && g != 0 || g < int(w)-1 || g > int(w)+1 {
			t.Errorf("light filter: subpixel %d is %d, want %d", i+1, g, w)
		}
	}
	dv, _ := testFonts(t)
	r := NewRenderer()
	r.Subpixel = SubpixelRGB
	var seen [3]*gfx.Surface
	for i, f := range []LCDFilter{LCDFilterDefault, LCDFilterLight, LCDFilterDefault} {
		seen[i] = gfx.NewSurface(60, 30)
		seen[i].Clear(gfx.RGB(255, 255, 255))
		r.LCDFilter = f
		r.DrawString(seen[i], NewFace(14, dv), "Illumi", 4, 20, gfx.RGB(0, 0, 0))
	}
	if bytes.Equal(seen[0].Pix, seen[1].Pix) || !bytes.Equal(seen[0].Pix, seen[2].Pix) {
		t.Error("the Renderer mixes the masks of the two filters up")
	}
	// A thin stem's three channels add up to the same light wherever it
	// stands, and the order swaps red and blue only.
	for q := range 12 {
		x := 3 + float64(q)/12
		rgb, bgr := subpixelMask(bar(x, x+1), false, false), subpixelMask(bar(x, x+1), true, false)
		sum := 0
		for i := 0; i < rgb.Stride; i += 3 {
			sum += int(rgb.Pix[i]) + int(rgb.Pix[i+1]) + int(rgb.Pix[i+2])
			if rgb.Pix[i] != bgr.Pix[i+2] || rgb.Pix[i+1] != bgr.Pix[i+1] || rgb.Pix[i+2] != bgr.Pix[i] {
				t.Fatalf("x %v: BGR is not RGB swapped", x)
			}
		}
		if sum < 3*255-12 || sum > 3*255+3 {
			t.Errorf("stem at %v: total coverage %d, want about %d", x, sum, 3*255)
		}
	}
}

// TestSubpixelFallback: subpixel text is coloured on an opaque surface
// and grey everywhere the doc of Renderer.Subpixel says, and a repaint of
// part of it matches the whole.
func TestSubpixelFallback(t *testing.T) {
	dv, _ := testFonts(t)
	black, white := gfx.RGB(0, 0, 0), gfx.RGB(255, 255, 255)
	grad := gfx.LinearGradient{End: gfx.Pt(60, 0), Stops: []gfx.Stop{{Offset: 0, Color: black}, {Offset: 1, Color: gfx.RGB(90, 90, 90)}}}
	draw := func(bg gfx.Color, paint gfx.Paint, set func(s *gfx.Surface)) *gfx.Surface {
		s := gfx.NewSurface(90, 30)
		s.Clear(bg)
		s.Save()
		set(s)
		r := NewRenderer()
		r.Subpixel, r.Hinting = SubpixelRGB, HintingSlight
		r.DrawString(s, NewFace(14, dv), "Illumi", 4, 20, paint)
		s.Restore()
		return s
	}
	coloured := func(s *gfx.Surface) bool {
		for i := 0; i < len(s.Pix); i += 4 {
			if s.Pix[i] != s.Pix[i+1] || s.Pix[i] != s.Pix[i+2] {
				return true
			}
		}
		return false
	}
	none := func(*gfx.Surface) {}
	for _, tc := range []struct {
		name  string
		bg    gfx.Color
		paint gfx.Paint
		set   func(s *gfx.Surface)
		want  bool
	}{
		{"opaque", white, black, none, true},
		{"scaled evenly", white, black, func(s *gfx.Surface) { s.SetTransform(gfx.Scale(1.25, 1.25)) }, true},
		{"transparent", gfx.Color{}, black, none, false},
		{"translucent", gfx.RGBA(255, 255, 255, 200), black, none, false},
		{"gradient", white, grad, none, false},
		{"layer", white, black, func(s *gfx.Surface) { s.SaveLayer(0.5, gfx.SrcOver) }, false},
		{"rotated", white, black, func(s *gfx.Surface) { s.SetTransform(gfx.Rotate(0.1)) }, false},
		{"stretched", white, black, func(s *gfx.Surface) { s.SetTransform(gfx.Scale(1.5, 1)) }, false},
	} {
		if got := coloured(draw(tc.bg, tc.paint, tc.set)); got != tc.want {
			t.Errorf("%s: coloured %v, want %v", tc.name, got, tc.want)
		}
	}
	full := draw(white, black, none)
	part := draw(white, black, func(s *gfx.Surface) { s.ClipRect(gfx.Rect{X: 13, Y: 9, W: 21, H: 8}) })
	for y := 9; y < 17; y++ {
		for x := 13; x < 34; x++ {
			if full.Pixel(x, y) != part.Pixel(x, y) {
				t.Fatalf("pixel (%d, %d) differs in a partial repaint", x, y)
			}
		}
	}
}
