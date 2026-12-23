package gfx

import (
	"image"
	"math"
	"testing"

	blurcore "git.radon.win/radon/radgo/radlib/image/gfx/internal/blur"
)

func TestFilterColorFunctions(t *testing.T) {
	px := func(f Filter, c Color) Color {
		s := NewSurface(1, 1)
		s.SaveFilterLayer(1, SrcOver, f)
		s.Clear(c)
		s.Restore()
		return s.Pixel(0, 0)
	}
	near8 := func(a, b uint8) bool { return int(a)+1 >= int(b) && int(b)+1 >= int(a) }
	for _, c := range []struct {
		name string
		f    Filter
		in   Color
		want Color
	}{
		// Values from the Filter Effects matrices, worked by hand.
		{"grayscale", Filter{Grayscale(1)}, RGB(255, 0, 0), RGB(54, 54, 54)},
		{"grayscale 0", Filter{Grayscale(0)}, RGB(255, 0, 0), RGB(255, 0, 0)},
		{"sepia", Filter{Sepia(1)}, RGB(255, 255, 255), RGB(255, 255, 239)},
		{"invert", Filter{Invert(1)}, RGB(10, 20, 30), RGB(245, 235, 225)},
		{"invert half", Filter{Invert(0.5)}, RGB(0, 255, 100), RGB(128, 128, 128)},
		{"brightness", Filter{Brightness(0.5)}, RGBA(200, 100, 50, 128), RGBA(100, 50, 25, 128)},
		{"brightness clamps", Filter{Brightness(3)}, RGB(200, 100, 50), RGB(255, 255, 150)},
		{"contrast", Filter{Contrast(0)}, RGB(200, 100, 50), RGB(128, 128, 128)},
		{"contrast 2", Filter{Contrast(2)}, RGB(192, 64, 128), RGB(255, 0, 128)},
		{"saturate 0", Filter{Saturate(0)}, RGB(0, 255, 0), RGB(182, 182, 182)},
		{"hue-rotate 0", Filter{HueRotate(0)}, RGB(12, 34, 56), RGB(12, 34, 56)},
		{"hue-rotate 180", Filter{HueRotate(math.Pi)}, RGB(255, 0, 0), RGB(0, 109, 109)},
		{"opacity", Filter{Opacity(0.5)}, RGB(255, 0, 0), RGBA(255, 0, 0, 128)},
		// Each step clamps: brightness(2) then brightness(0.5) is not
		// the identity.
		{"clamped chain", Filter{Brightness(2), Brightness(0.5)}, RGB(200, 100, 50), RGB(128, 100, 50)},
		// Hostile amounts are ignored.
		{"nan", Filter{Brightness(math.NaN()), Invert(math.Inf(1)), HueRotate(math.Inf(-1))}, RGB(1, 2, 3), RGB(1, 2, 3)},
		{"matrix", Filter{ColorMatrix([20]float64{0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 1, 0})}, RGB(10, 20, 30), RGB(30, 20, 10)},
	} {
		got := px(c.f, c.in)
		if !near8(got.R, c.want.R) || !near8(got.G, c.want.G) || !near8(got.B, c.want.B) || !near8(got.A, c.want.A) {
			t.Errorf("%s: %v gives %v, want %v", c.name, c.in, got, c.want)
		}
	}
	// A matrix that makes alpha from nothing fills the transparent
	// pixels too.
	s := NewSurface(4, 4)
	s.SaveFilterLayer(1, SrcOver, Filter{ColorMatrix([20]float64{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})})
	s.Restore()
	if s.Pixel(2, 2) != RGB(255, 0, 0) {
		t.Errorf("alpha offset gave %v", s.Pixel(2, 2))
	}
}

func TestFilterLayerBlur(t *testing.T) {
	// A blurred layer equals drawing, then blurring the whole buffer.
	want := NewSurface(60, 60)
	want.FillRect(Rect{X: 20, Y: 20, W: 20, H: 10}, RGB(200, 40, 10))
	want.Blur(image.Rect(0, 0, 60, 60), 4)

	got := NewSurface(60, 60)
	got.SaveFilterLayer(1, SrcOver, Filter{Blur(4)})
	got.FillRect(Rect{X: 20, Y: 20, W: 20, H: 10}, RGB(200, 40, 10))
	got.Restore()
	for i := range want.Pix {
		if d := int(want.Pix[i]) - int(got.Pix[i]); d < -1 || d > 1 {
			t.Fatalf("byte %d: %d, want %d", i, got.Pix[i], want.Pix[i])
		}
	}

	// Content just outside the clip blurs into it; the result stays
	// inside the clip.
	s := NewSurface(60, 60)
	s.ClipRect(Rect{W: 30, H: 60})
	s.SaveFilterLayer(1, SrcOver, Filter{Blur(3)})
	s.FillRect(Rect{X: 31, Y: 0, W: 20, H: 60}, RGB(0, 0, 0))
	s.Restore()
	if a := alphaAt(s, 29, 30); a < 40 {
		t.Errorf("content outside the clip did not blur in: alpha %d", a)
	}
	if a := alphaAt(s, 31, 30); a != 0 {
		t.Errorf("drew outside the clip: alpha %d", a)
	}

	// Group opacity, the blend mode and the path clip apply to the
	// filtered result.
	s = NewSurface(20, 20)
	s.Clear(RGB(255, 255, 255))
	s.ClipPath(NewPath().Rect(Rect{W: 10, H: 20}))
	s.SaveFilterLayer(0.5, Multiply, Filter{Invert(1)})
	s.FillRect(Rect{W: 20, H: 20}, RGB(255, 255, 255)) // inverted to black
	s.Restore()
	if c := s.Pixel(5, 5); c.R < 126 || c.R > 129 {
		t.Errorf("half-opacity multiply of black over white: %v", c)
	}
	if c := s.Pixel(15, 5); c != RGB(255, 255, 255) {
		t.Errorf("outside the path clip: %v", c)
	}
}

func TestFilterDropShadow(t *testing.T) {
	// drop-shadow() of a rectangle matches DrawShadow plus the
	// rectangle.
	r := Rect{X: 15, Y: 15, W: 20, H: 12}
	for _, blur := range []float64{0, 6} {
		want := NewSurface(60, 60)
		want.Clear(RGB(255, 255, 255))
		want.DrawShadow(NewPath().Rect(r), Pt(4, 6), blur, RGBA(0, 0, 80, 200))
		want.FillRect(r, RGB(250, 200, 0))

		got := NewSurface(60, 60)
		got.Clear(RGB(255, 255, 255))
		got.SaveFilterLayer(1, SrcOver, Filter{DropShadow(Pt(4, 6), blur, RGBA(0, 0, 80, 200))})
		got.FillRect(r, RGB(250, 200, 0))
		got.Restore()
		bad := 0
		for i := range want.Pix {
			if d := int(want.Pix[i]) - int(got.Pix[i]); d < -2 || d > 2 {
				bad++
			}
		}
		if bad > 0 {
			t.Errorf("blur %v: %d bytes differ from DrawShadow", blur, bad)
		}
	}
}

func TestBackdropFilter(t *testing.T) {
	stripes := func() *Surface {
		s := NewSurface(40, 40)
		for x := 0; x < 40; x += 4 {
			s.FillRect(Rect{X: float64(x), W: 2, H: 40}, RGB(0, 0, 0))
			s.FillRect(Rect{X: float64(x + 2), W: 2, H: 40}, RGB(255, 255, 255))
		}
		return s
	}
	s := stripes()
	box := NewPath().Rect(Rect{X: 10, Y: 10, W: 20, H: 20})
	s.BackdropFilter(box, Filter{Invert(1)})
	for y := 0; y < 40; y++ {
		for x := 0; x < 40; x++ {
			in := x >= 10 && x < 30 && y >= 10 && y < 30
			orig := uint8(255)
			if x%4 < 2 {
				orig = 0
			}
			want := orig
			if in {
				want = 255 - orig
			}
			if c := s.Pixel(x, y); c.R != want || c.A != 255 {
				t.Fatalf("(%d,%d) = %v, want %d", x, y, c, want)
			}
		}
	}

	// Blurring a flat colour leaves it flat: the edges are mirrored,
	// not faded to transparent.
	s = NewSurface(40, 40)
	s.Clear(RGB(30, 120, 200))
	s.BackdropFilter(NewPath().Rect(Rect{X: 5, Y: 5, W: 30, H: 30}), Filter{Blur(6)})
	for _, p := range []image.Point{{5, 5}, {34, 20}, {20, 20}, {20, 34}} {
		if c := s.Pixel(p.X, p.Y); c != RGB(30, 120, 200) {
			t.Errorf("flat backdrop blurred to %v at %v", c, p)
		}
	}

	// Stripes blur to grey inside a circle; outside stays sharp, and the
	// clip limits it.
	s = stripes()
	s.ClipRect(Rect{W: 20, H: 40})
	s.BackdropFilter(NewPath().Circle(20, 20, 12), Filter{Blur(3)})
	if c := s.Pixel(15, 20); c.R < 100 || c.R > 155 {
		t.Errorf("inside: %v", c)
	}
	if c := s.Pixel(25, 20); c.R != 0 && c.R != 255 {
		t.Errorf("clip ignored: %v", c)
	}
	if c := s.Pixel(9, 9); c.R != 0 && c.R != 255 {
		t.Errorf("outside the circle: %v", c)
	}
}

func TestFilterHostile(t *testing.T) {
	s := NewSurface(30, 30)
	s.SaveFilterLayer(1, SrcOver, Filter{Blur(1e9), DropShadow(Pt(1e9, -1e9), math.Inf(1), RGB(0, 0, 0)), DropShadow(Pt(math.NaN(), 0), 2, RGB(0, 0, 0))})
	if b := s.Clip(); b.Dx() > 30+2*MaxFilterReach {
		t.Errorf("layer reach %v", b)
	}
	s.FillRect(Rect{W: 30, H: 30}, RGB(1, 2, 3))
	s.Restore()
	// Inside any layer, ResetClip stays within the layer.
	s.ClipRect(Rect{X: 10, Y: 10, W: 10, H: 10})
	s.SaveLayer(1, SrcOver)
	s.ResetClip()
	s.FillRect(Rect{W: 30, H: 30}, RGB(0, 0, 0))
	s.Restore()
	s.BackdropFilter(NewPath().Rect(Rect{X: -1e9, Y: -1e9, W: 2e9, H: 2e9}), Filter{Blur(2)})
	s.BackdropFilter(nil, Filter{Blur(2)})
	s.BackdropFilter(NewPath().Rect(Rect{X: 1, Y: 1, W: 0.2, H: 0.2}), Filter{Blur(200)})
}

func BenchmarkBackdropBlur(b *testing.B) {
	s := NewSurface(800, 600)
	s.Clear(RGB(20, 40, 60))
	p := NewPath().RoundRect(Rect{X: 200, Y: 150, W: 400, H: 300}, 12)
	for b.Loop() {
		s.BackdropFilter(p, Filter{Blur(12)})
	}
}

// gaussRef blurs premultiplied pixels with a true Gaussian in floats,
// pixels outside counting as transparent.
func gaussRef(pix []byte, w, h int, sigma float64) []float64 {
	r := int(math.Ceil(4 * sigma))
	k := make([]float64, 2*r+1)
	sum := 0.0
	for i := -r; i <= r; i++ {
		k[i+r] = math.Exp(-float64(i*i) / (2 * sigma * sigma))
		sum += k[i+r]
	}
	a := make([]float64, len(pix))
	for i, v := range pix {
		a[i] = float64(v)
	}
	b := make([]float64, len(pix))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			for c := 0; c < 4; c++ {
				v := 0.0
				for i := max(-r, -x); i <= min(r, w-1-x); i++ {
					v += k[i+r] * a[(y*w+x+i)*4+c]
				}
				b[(y*w+x)*4+c] = v / sum
			}
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			for c := 0; c < 4; c++ {
				v := 0.0
				for i := max(-r, -y); i <= min(r, h-1-y); i++ {
					v += k[i+r] * b[((y+i)*w+x)*4+c]
				}
				a[(y*w+x)*4+c] = v / sum
			}
		}
	}
	return a
}

func TestDownsampledBlur(t *testing.T) {
	// Large blurs run downsampled; they stay close to a true Gaussian
	// (closer than the full-size three-box blur, whose box widths are
	// coarse).
	const w, h = 160, 120
	src := NewSurface(w, h)
	for i := range 12 {
		f := float64(i)
		src.FillRect(Rect{X: math.Mod(f*37, w), Y: math.Mod(f*23, h), W: 10 + math.Mod(f*13, 40), H: 8 + math.Mod(f*17, 30)},
			RGBA(uint8(i*20), uint8(255-i*20), uint8(i*7), uint8(120+i*10)))
	}
	for _, sigma := range []float64{8, 12, 20, 40} {
		ref := gaussRef(src.Pix, w, h, sigma)
		s := NewSurface(w, h)
		copy(s.Pix, src.Pix)
		blurPix(s.Pix, w, h, s.Stride, sigma)
		worst, sum := 0.0, 0.0
		for i := range s.Pix {
			d := math.Abs(float64(s.Pix[i]) - ref[i])
			worst, sum = max(worst, d), sum+d
		}
		if mean := sum / float64(len(s.Pix)); worst > 16 || mean > 2.5 {
			t.Errorf("σ %v: worst %.1f, mean %.2f levels from a Gaussian", sigma, worst, mean)
		}
	}
}

func TestMaxBlurSigmaShared(t *testing.T) {
	if MaxBlurSigma != blurcore.MaxSigma {
		t.Fatalf("MaxBlurSigma %v, blur core caps at %v", MaxBlurSigma, blurcore.MaxSigma)
	}
}
