package gfx

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

var blendNames = map[string]BlendMode{
	"src-over": SrcOver, "src": Src, "src-in": SrcIn, "src-out": SrcOut,
	"src-atop": SrcAtop, "dst-over": DstOver, "dst-in": DstIn, "dst-out": DstOut,
	"dst-atop": DstAtop, "xor": Xor, "plus": Plus, "multiply": Multiply,
	"screen": Screen, "overlay": Overlay, "darken": Darken, "lighten": Lighten,
	"color-dodge": ColorDodge, "color-burn": ColorBurn, "hard-light": HardLight,
	"soft-light": SoftLight, "difference": Difference, "exclusion": Exclusion,
	"hue": Hue, "saturation": Saturation, "color": ColorMode, "luminosity": Luminosity,
}

func readPNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// compareImage returns how many pixels differ by more than tol in any
// premultiplied channel, and the largest difference, skipping pixels
// where skip says so.
func compareImage(s *Surface, img image.Image, tol int, skip func(x, y int) bool) (bad, worst int) {
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			if skip != nil && skip(x, y) {
				continue
			}
			r, g, b, a := img.At(x, y).RGBA()
			want := [4]int{int(b >> 8), int(g >> 8), int(r >> 8), int(a >> 8)}
			i := y*s.Stride + x*4
			d := 0
			for k := 0; k < 4; k++ {
				d = max(d, abs(int(s.Pix[i+k])-want[k]))
			}
			worst = max(worst, d)
			if d > tol {
				bad++
			}
		}
	}
	return
}

// nearEdge reports pixels within one pixel of partial coverage of p,
// where two anti-aliasing rasterizers may disagree slightly.
func nearEdge(p *Path, w, h int) func(x, y int) bool {
	m := RasterizeMask(p, Identity, 0)
	partial := func(x, y int) bool {
		x, y = x-m.X, y-m.Y
		if x < 0 || y < 0 || x >= m.W || y >= m.H {
			return false
		}
		v := m.Pix[y*m.Stride+x]
		return v != 0 && v != 255
	}
	return func(x, y int) bool {
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				if partial(x+dx, y+dy) {
					return true
				}
			}
		}
		return false
	}
}

// Every blend mode matches cairo (pixman), which implements the same
// W3C formulas and treats the same operators as unbounded. Goldens come
// from testdata/blend.py.
func TestBlendModesMatchCairo(t *testing.T) {
	for name, mode := range blendNames {
		t.Run(name, func(t *testing.T) {
			s := NewSurface(48, 48)
			s.FillRect(Rect{W: 48, H: 48}, LinearGradient{End: Pt(48, 0), Stops: []Stop{
				{0, RGBA(26, 77, 230, 230)}, {1, RGBA(242, 217, 26, 128)}}, Unpremultiplied: true})
			s.FillRect(Rect{Y: 30, W: 48, H: 10}, RGB(51, 179, 102))
			s.ClipRect(Rect{X: 4, Y: 4, W: 40, H: 40})
			s.SetBlendMode(mode)
			var c Path
			c.Ellipse(24, 22, 14, 14)
			s.Fill(&c, RGBA(200, 60, 30, 191))
			// Pixman's 8-bit HSL saturation works on premultiplied
			// values, which quantizes nearly grey backdrops differently.
			tol := 2
			if mode == Saturation {
				tol = 6
			}
			bad, worst := compareImage(s, readPNG(t, filepath.Join("testdata/blend", name+".png")), tol, nearEdge(&c, 48, 48))
			if bad > 0 {
				t.Errorf("%s: %d pixels differ by more than %d (worst %d)", name, bad, tol, worst)
			}
		})
	}
}

func TestGlobalAlpha(t *testing.T) {
	half := RGBA(200, 40, 10, 128)
	for name, draw := range map[string]func(s *Surface, c Color){
		"FillRect fast": func(s *Surface, c Color) { s.FillRect(Rect{X: 2, Y: 2, W: 10, H: 10}, c) },
		"Fill":          func(s *Surface, c Color) { s.Fill(NewPath().Ellipse(7, 7, 5, 5), c) },
		"DrawMask": func(s *Surface, c Color) {
			s.DrawMask(RasterizeMask(NewPath().Rect(Rect{X: 2, Y: 2, W: 10, H: 10}), Identity, 0), 0, 0, c)
		},
	} {
		a := NewSurface(16, 16)
		a.Clear(RGB(255, 255, 255))
		a.SetAlpha(0.5)
		draw(a, RGB(200, 40, 10))
		b := NewSurface(16, 16)
		b.Clear(RGB(255, 255, 255))
		draw(b, half)
		for i := range a.Pix {
			if abs(int(a.Pix[i])-int(b.Pix[i])) > 1 {
				t.Fatalf("%s: byte %d is %d with SetAlpha, %d with a translucent colour", name, i, a.Pix[i], b.Pix[i])
			}
		}
	}
	// DrawImage at 1:1 leaves its fast path to apply the alpha.
	img := NewSurface(4, 4)
	img.Clear(RGB(0, 0, 0))
	s := NewSurface(4, 4)
	s.Clear(RGB(255, 255, 255))
	s.SetAlpha(0.25)
	s.DrawImage(img, Rect{W: 4, H: 4})
	if p := s.Pixel(1, 1); p.R < 185 || p.R > 195 {
		t.Errorf("DrawImage with alpha 0.25 gave %v", p)
	}
	// Clear ignores alpha and blend mode; Save and Restore keep them.
	s.Save()
	s.SetAlpha(0.1)
	s.SetBlendMode(Multiply)
	s.Clear(RGB(9, 9, 9))
	if s.Pixel(0, 0) != RGB(9, 9, 9) {
		t.Error("Clear applied alpha or blend mode")
	}
	s.Restore()
	if math.Abs(s.Alpha()-0.25) > 0.5/255 || s.BlendMode() != SrcOver {
		t.Errorf("Restore: alpha %v mode %v", s.Alpha(), s.BlendMode())
	}
	s.ResetState()
	if s.Alpha() != 1 {
		t.Error("ResetState kept the alpha")
	}
}

// A layer composites as one: overlapping shapes inside it do not show
// through each other.
func TestSaveLayerGroupOpacity(t *testing.T) {
	draw := func(s *Surface) {
		s.FillRect(Rect{X: 2, Y: 2, W: 10, H: 10}, RGB(255, 0, 0))
		s.FillRect(Rect{X: 6, Y: 6, W: 10, H: 10}, RGB(255, 0, 0))
	}
	s := NewSurface(20, 20)
	s.Clear(RGB(255, 255, 255))
	s.SaveLayer(0.5, SrcOver)
	draw(s)
	s.Restore()
	if s.Pixel(3, 3) != s.Pixel(8, 8) || s.Pixel(3, 3) == RGB(255, 255, 255) {
		t.Errorf("group opacity: single %v, overlap %v", s.Pixel(3, 3), s.Pixel(8, 8))
	}
	// Per-shape alpha does show the overlap.
	s.Clear(RGB(255, 255, 255))
	s.SetAlpha(0.5)
	draw(s)
	if s.Pixel(3, 3) == s.Pixel(8, 8) {
		t.Error("per-shape alpha should darken the overlap")
	}
	// Nested layers and a blend mode on the layer.
	s = NewSurface(20, 20)
	s.Clear(RGB(128, 128, 128))
	s.SaveLayer(1, Multiply)
	s.SaveLayer(1, SrcOver)
	s.FillRect(Rect{W: 10, H: 20}, RGB(255, 255, 255))
	s.Restore()
	s.FillRect(Rect{X: 10, W: 10, H: 20}, RGB(0, 0, 0))
	s.Restore()
	if s.Pixel(5, 5) != RGB(128, 128, 128) || s.Pixel(15, 5) != RGB(0, 0, 0) {
		t.Errorf("multiply layer: %v %v", s.Pixel(5, 5), s.Pixel(15, 5))
	}
	if s.layer != nil || len(s.stack) != 0 {
		t.Error("layers left behind")
	}
	// The layer goes through the path clip once, not twice.
	a := NewSurface(30, 30)
	a.ClipPath(NewPath().Ellipse(15, 15, 10, 10))
	a.SaveLayer(1, SrcOver)
	a.Clear(RGB(0, 0, 0))
	a.Restore()
	b := NewSurface(30, 30)
	b.Fill(NewPath().Ellipse(15, 15, 10, 10), RGB(0, 0, 0))
	for i := 3; i < len(a.Pix); i += 4 {
		if abs(int(a.Pix[i])-int(b.Pix[i])) > 1 {
			t.Fatalf("pixel %d: layer through clip %d, filled %d", i/4, a.Pix[i], b.Pix[i])
		}
	}
	// ResetState drops unfinished layers and draws to the surface again.
	a.SaveLayer(1, SrcOver)
	a.ResetState()
	a.Clear(RGB(1, 2, 3))
	if a.Pixel(0, 0) != RGB(1, 2, 3) {
		t.Error("drawing after ResetState did not reach the surface")
	}
}

func TestBlur(t *testing.T) {
	for _, sigma := range []float64{0.8, 1.5, 3, 6.5, 10} {
		s := NewSurface(101, 101)
		s.FillRect(Rect{X: 48, Y: 48, W: 5, H: 5}, RGB(255, 255, 255))
		before := alphaSum(s)
		s.Blur(image.Rect(0, 0, 101, 101), sigma)
		after := alphaSum(s)
		if math.Abs(after-before)/before > 0.03 {
			t.Errorf("σ %v: alpha sum %v became %v", sigma, before, after)
		}
		// The spread matches σ (the box approximation within 10%,
		// allowing for the 5-pixel source).
		var m2, w float64
		for x := 0; x < 101; x++ {
			a := float64(alphaAt(s, x, 50))
			m2 += a * float64((x-50)*(x-50))
			w += a
		}
		got := math.Sqrt(m2/w - 2) // the source's own variance is 2
		if math.Abs(got-sigma)/sigma > 0.1 {
			t.Errorf("σ %v: measured %.2f", sigma, got)
		}
		// Blurs from σ 8 up run downsampled, on a grid that can shift
		// the result by a fraction of a level.
		tol := 0
		if sigma >= 8 {
			tol = 2
		}
		d1 := int(alphaAt(s, 50-7, 50)) - int(alphaAt(s, 50+7, 50))
		d2 := int(alphaAt(s, 50, 50-5)) - int(alphaAt(s, 50+5, 50))
		if max(d1, -d1, d2, -d2) > tol {
			t.Errorf("σ %v: not symmetric (%d, %d)", sigma, d1, d2)
		}
	}
	// The clip bounds the blur; huge σ is capped.
	s := NewSurface(40, 40)
	s.FillRect(Rect{X: 18, Y: 18, W: 4, H: 4}, RGB(0, 0, 0))
	s.ClipRect(Rect{W: 20, H: 40})
	s.Blur(image.Rect(0, 0, 40, 40), 1e9)
	if alphaAt(s, 21, 19) != 255 {
		t.Error("blur reached outside the clip")
	}
	if m := BlurMask(&Mask{W: 1, H: 1, Stride: 1, Pix: []uint8{255}}, math.Inf(1)); m.W > 2000 {
		t.Errorf("infinite σ made a %dx%d mask", m.W, m.H)
	}
}

func TestDrawShadow(t *testing.T) {
	s := NewSurface(60, 60)
	s.Clear(RGB(255, 255, 255))
	r := NewPath().Rect(Rect{X: 10, Y: 10, W: 20, H: 20})
	s.DrawShadow(r, Pt(5, 8), 0, RGBA(0, 0, 0, 255))
	if s.Pixel(16, 19).R != 0 || s.Pixel(34, 37).R != 0 || s.Pixel(36, 20).R != 255 || s.Pixel(12, 12).R != 255 {
		t.Error("hard shadow not at the offset")
	}
	s.Clear(RGB(255, 255, 255))
	s.DrawShadow(r, Pt(0, 0), 8, RGBA(0, 0, 0, 255))
	// Soft: dark in the middle, half way at the edge, fading outside.
	if c, e, o := s.Pixel(20, 20).R, s.Pixel(10, 20).R, s.Pixel(3, 20).R; !(c < 20 && e > 100 && e < 155 && o > 200 && o < 255) {
		t.Errorf("soft shadow profile centre %d edge %d outside %d", c, e, o)
	}
	// Off-screen shapes cost nothing and draw nothing.
	s.Clear(RGB(255, 255, 255))
	s.DrawShadow(NewPath().Rect(Rect{X: 1e7, Y: 1e7, W: 1e7, H: 1e7}), Pt(0, 0), 20, RGB(0, 0, 0))
	if s.Pixel(59, 59) != RGB(255, 255, 255) {
		t.Error("far shadow drew")
	}
}
