package gfx

import (
	"encoding/json"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

type gradientCase struct {
	Name   string    `json:"name"`
	Kind   string    `json:"kind"`
	P      []float64 `json:"p"`
	Spread string    `json:"spread"`
	Matrix []float64 `json:"matrix"`
	Unpre  bool      `json:"unpremul"`
	Stops  [][2]any  `json:"stops"`
}

func hexColor(t *testing.T, s string) Color {
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) == 8 {
		return RGBA(uint8(v>>24), uint8(v>>16), uint8(v>>8), uint8(v))
	}
	return RGB(uint8(v>>16), uint8(v>>8), uint8(v))
}

// fillDevice fills the whole surface under the current transform.
func fillDevice(s *Surface, paint Paint) {
	inv, _ := s.Transform().Invert()
	var p Path
	w, h := float64(s.W), float64(s.H)
	for i, q := range []Point{{0, 0}, {w, 0}, {w, h}, {0, h}} {
		u := inv.Apply(q)
		if i == 0 {
			p.MoveTo(u.X, u.Y)
		} else {
			p.LineTo(u.X, u.Y)
		}
	}
	p.Close()
	s.Fill(&p, paint)
}

// Linear and radial gradients match cairo (pixman), which implements the
// same two-circle model as the HTML canvas, within rounding. Goldens come
// from testdata/gradients.py.
func TestGradientsMatchCairo(t *testing.T) {
	b, err := os.ReadFile("testdata/gradients.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []gradientCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	spreads := map[string]Spread{"pad": Pad, "repeat": Repeat, "reflect": Reflect}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var stops []Stop
			for _, st := range c.Stops {
				stops = append(stops, Stop{st[0].(float64), hexColor(t, st[1].(string))})
			}
			var paint Paint
			p := c.P
			if c.Kind == "linear" {
				paint = LinearGradient{Start: Pt(p[0], p[1]), End: Pt(p[2], p[3]), Stops: stops, Spread: spreads[c.Spread], Unpremultiplied: c.Unpre}
			} else {
				paint = RadialGradient{C0: Pt(p[0], p[1]), R0: p[2], C1: Pt(p[3], p[4]), R1: p[5], Stops: stops, Spread: spreads[c.Spread], Unpremultiplied: c.Unpre}
			}
			s := NewSurface(64, 64)
			if m := c.Matrix; m != nil {
				s.SetTransform(Affine{m[0], m[1], m[2], m[3], m[4], m[5]})
			}
			fillDevice(s, paint)
			f, err := os.Open(filepath.Join("testdata/gradients", c.Name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			bad, worst := 0, 0
			for y := 0; y < 64; y++ {
				for x := 0; x < 64; x++ {
					r, g, b, a := img.At(x, y).RGBA()
					want := [4]int{int(b >> 8), int(g >> 8), int(r >> 8), int(a >> 8)}
					i := y*s.Stride + x*4
					d := 0
					for k := 0; k < 4; k++ {
						d = max(d, abs(int(s.Pix[i+k])-want[k]))
					}
					worst = max(worst, d)
					// Pixels where t jumps (hard stops, the repeat seam,
					// the edge of a cone) may land on either side.
					if d > 2 {
						bad++
					}
				}
			}
			t.Logf("%d pixels over 2, worst %d", bad, worst)
			if bad > 8 {
				t.Errorf("%d pixels differ by more than 2 (worst %d)", bad, worst)
			}
		})
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func pixelNear(t *testing.T, s *Surface, x, y int, want Color, tol int) {
	t.Helper()
	got := s.Pixel(x, y)
	if abs(int(got.R)-int(want.R)) > tol || abs(int(got.G)-int(want.G)) > tol ||
		abs(int(got.B)-int(want.B)) > tol || abs(int(got.A)-int(want.A)) > tol {
		t.Errorf("pixel (%d,%d) = %v, want %v", x, y, got, want)
	}
}

func TestLinearGradientRamp(t *testing.T) {
	s := NewSurface(256, 2)
	s.FillRect(Rect{W: 256, H: 2}, LinearGradient{Start: Pt(0, 0), End: Pt(256, 0), Stops: []Stop{{0, RGB(0, 0, 0)}, {1, RGB(255, 255, 255)}}})
	for x := 0; x < 256; x++ {
		v := uint8(math.Round((float64(x) + 0.5) / 256 * 255))
		pixelNear(t, s, x, 1, RGB(v, v, v), 1)
	}
}

// Premultiplied interpolation (CSS) keeps the colour of a fade to
// transparent; unpremultiplied (canvas) mixes in the transparent stop's
// colour.
func TestGradientInterpolation(t *testing.T) {
	stops := []Stop{{0, RGBA(255, 0, 0, 0)}, {1, RGB(0, 0, 255)}}
	s := NewSurface(101, 1)
	s.FillRect(Rect{W: 101, H: 1}, LinearGradient{Start: Pt(0.5, 0), End: Pt(100.5, 0), Stops: stops})
	pixelNear(t, s, 50, 0, RGBA(0, 0, 255, 128), 2)
	s = NewSurface(101, 1)
	s.FillRect(Rect{W: 101, H: 1}, LinearGradient{Start: Pt(0.5, 0), End: Pt(100.5, 0), Stops: stops, Unpremultiplied: true})
	pixelNear(t, s, 50, 0, RGBA(128, 0, 127, 128), 2)
}

func TestGradientEdgeCases(t *testing.T) {
	red := RGB(255, 0, 0)
	draw := func(p Paint) *Surface {
		s := NewSurface(8, 8)
		s.FillRect(Rect{W: 8, H: 8}, p)
		return s
	}
	for name, p := range map[string]Paint{
		"no stops":        LinearGradient{Start: Pt(0, 0), End: Pt(8, 0)},
		"zero length":     LinearGradient{Start: Pt(3, 3), End: Pt(3, 3), Stops: []Stop{{0, red}}},
		"equal circles":   RadialGradient{C0: Pt(4, 4), R0: 2, C1: Pt(4, 4), R1: 2, Stops: []Stop{{0, red}}},
		"negative radius": RadialGradient{C0: Pt(4, 4), R0: -1, C1: Pt(4, 4), R1: 2, Stops: []Stop{{0, red}}},
		"NaN start":       LinearGradient{Start: Pt(math.NaN(), 0), End: Pt(8, 0), Stops: []Stop{{0, red}}},
		"empty pattern":   Pattern{},
	} {
		if alphaSum(draw(p)) != 0 {
			t.Errorf("%s painted something", name)
		}
	}
	// One stop is a solid colour; offsets out of order are raised.
	s := draw(Radial(Pt(4, 4), 3, Stop{0.5, red}))
	pixelNear(t, s, 0, 0, red, 0)
	s = draw(LinearGradient{Start: Pt(0, 0), End: Pt(8, 0), Stops: []Stop{{0.5, red}, {0.2, RGB(0, 0, 255)}, {math.NaN(), RGB(0, 255, 0)}}})
	pixelNear(t, s, 1, 1, red, 0)
	pixelNear(t, s, 6, 1, RGB(0, 255, 0), 0)
}

func TestConicGradient(t *testing.T) {
	s := NewSurface(64, 64)
	stops := []Stop{{0, RGB(0, 0, 0)}, {1, RGB(255, 255, 255)}}
	s.FillRect(Rect{W: 64, H: 64}, ConicGradient{Center: Pt(32, 32), Stops: stops})
	// A quarter turn clockwise from +x is straight down on screen.
	for _, c := range []struct {
		x, y int
		t    float64
	}{{60, 32, 0.0}, {32, 60, 0.25}, {4, 32, 0.5}, {32, 4, 0.75}} {
		got := float64(s.Pixel(c.x, c.y).R) / 255
		if math.Abs(got-c.t) > 0.03 {
			t.Errorf("(%d,%d): t %.3f, want %.3f", c.x, c.y, got, c.t)
		}
	}
	// Angle rotates the start.
	s.FillRect(Rect{W: 64, H: 64}, ConicGradient{Center: Pt(32, 32), Angle: math.Pi / 2, Stops: stops})
	if got := float64(s.Pixel(4, 32).R) / 255; math.Abs(got-0.25) > 0.03 {
		t.Errorf("rotated: t %.3f at the left, want 0.25", got)
	}
}

// A gradient is fixed in user space: drawing under a scale is the same as
// drawing a scaled gradient.
func TestGradientFollowsTransform(t *testing.T) {
	stops := []Stop{{0, RGB(255, 0, 0)}, {1, RGB(0, 0, 255)}}
	a := NewSurface(40, 40)
	a.Scale(2, 2)
	a.FillRect(Rect{W: 20, H: 20}, Radial(Pt(10, 8), 9, stops...))
	b := NewSurface(40, 40)
	b.FillRect(Rect{W: 40, H: 40}, Radial(Pt(20, 16), 18, stops...))
	for i := range a.Pix {
		if abs(int(a.Pix[i])-int(b.Pix[i])) > 1 {
			t.Fatalf("byte %d: %d vs %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

func TestPattern(t *testing.T) {
	tile := NewSurface(2, 2)
	tile.Set(0, 0, RGB(255, 0, 0))
	tile.Set(1, 0, RGB(0, 255, 0))
	tile.Set(0, 1, RGB(0, 0, 255))
	tile.Set(1, 1, RGB(255, 255, 255))
	s := NewSurface(6, 6)
	s.FillRect(Rect{W: 6, H: 6}, Pattern{Image: tile, RepeatX: true, RepeatY: true, Nearest: true})
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			if s.Pixel(x, y) != tile.Pixel(x%2, y%2) {
				t.Fatalf("(%d,%d) = %v, want %v", x, y, s.Pixel(x, y), tile.Pixel(x%2, y%2))
			}
		}
	}
	// Without repeat, nothing outside the image; Transform places it.
	s = NewSurface(6, 6)
	s.FillRect(Rect{W: 6, H: 6}, Pattern{Image: tile, Transform: Translate(2, 3), Nearest: true})
	if s.Pixel(2, 3) != tile.Pixel(0, 0) || s.Pixel(3, 4) != tile.Pixel(1, 1) {
		t.Error("pattern not placed by its transform")
	}
	if s.Pixel(1, 3).A != 0 || s.Pixel(4, 3).A != 0 || s.Pixel(2, 5).A != 0 {
		t.Error("pattern painted outside the image without repeat")
	}
	// Bilinear sampling at a 2x scale blends neighbours.
	s = NewSurface(4, 1)
	s.FillRect(Rect{W: 4, H: 1}, Pattern{Image: tile, Transform: Scale(2, 2), RepeatX: true})
	if p := s.Pixel(1, 0); p.R == 0 || p.G == 0 {
		t.Errorf("bilinear sample %v does not mix red and green", p)
	}
}

// Clipping to a circle and filling a rectangle gives the circle.
func TestClipPath(t *testing.T) {
	var circle Path
	circle.Ellipse(20, 20, 12, 12)
	a := NewSurface(40, 40)
	a.ClipPath(&circle)
	a.FillRect(Rect{W: 40, H: 40}, RGB(0, 0, 0))
	b := NewSurface(40, 40)
	b.Fill(&circle, RGB(0, 0, 0))
	for i := 3; i < len(a.Pix); i += 4 {
		if abs(int(a.Pix[i])-int(b.Pix[i])) > 1 {
			t.Fatalf("alpha at %d: clipped %d, filled %d", i/4, a.Pix[i], b.Pix[i])
		}
	}
	if a.Clip() != image.Rect(8, 8, 32, 32) {
		t.Errorf("clip bounds %v", a.Clip())
	}

	// Every drawing operation respects it, and Restore drops it.
	img := NewSurface(40, 40)
	img.Clear(RGB(0, 128, 0))
	var m Path
	m.Rect(Rect{W: 40, H: 40})
	mask := RasterizeMask(&m, Identity, 0)
	text := func(s *Surface) { s.DrawMask(mask, 0, 0, RGB(0, 0, 255)) }
	for name, op := range map[string]func(*Surface){
		"Clear":     func(s *Surface) { s.Clear(RGB(255, 0, 0)) },
		"FillRect":  func(s *Surface) { s.FillRect(Rect{W: 40, H: 40}, RGB(255, 0, 0)) },
		"DrawImage": func(s *Surface) { s.DrawImage(img, Rect{W: 40, H: 40}) },
		"DrawMask":  text,
		"gradient": func(s *Surface) {
			s.FillRect(Rect{W: 40, H: 40}, LinearGradient{End: Pt(40, 0), Stops: []Stop{{0, RGB(9, 9, 9)}}})
		},
		"Stroke": func(s *Surface) {
			var p Path
			p.MoveTo(0, 20)
			p.LineTo(40, 20)
			s.Stroke(&p, StrokeStyle{Width: 40}, RGB(255, 0, 0))
		},
	} {
		s := NewSurface(40, 40)
		s.Clear(RGB(255, 255, 255))
		s.Save()
		s.ClipPath(&circle)
		op(s)
		s.Restore()
		if s.Pixel(2, 2) != RGB(255, 255, 255) || s.Pixel(37, 20) != RGB(255, 255, 255) {
			t.Errorf("%s drew outside the clip path", name)
		}
		if s.Pixel(20, 20) == RGB(255, 255, 255) {
			t.Errorf("%s drew nothing inside the clip path", name)
		}
		if s.st.cm != nil || s.Clip() != image.Rect(0, 0, 40, 40) {
			t.Errorf("%s: Restore kept the clip", name)
		}
		// Edge pixels are blended, not replaced.
		if p := s.Pixel(8, 20); p == RGB(255, 255, 255) {
			t.Errorf("%s: edge pixel untouched", name)
		}
	}
}

func TestClipPathNesting(t *testing.T) {
	var a, b Path
	a.Ellipse(14, 20, 10, 10)
	b.Ellipse(26, 20, 10, 10)
	s := NewSurface(40, 40)
	s.ClipPath(&a)
	s.ClipPath(&b)
	s.FillRect(Rect{W: 40, H: 40}, RGB(0, 0, 0))
	if s.Pixel(20, 20).A != 255 || s.Pixel(8, 20).A != 0 || s.Pixel(32, 20).A != 0 {
		t.Error("nested clip is not the intersection")
	}
	// A rectangle on pixel edges needs no mask.
	s = NewSurface(40, 40)
	var r Path
	r.Rect(Rect{X: 4, Y: 5, W: 10, H: 11})
	s.ClipPath(&r)
	if s.st.cm != nil || s.Clip() != image.Rect(4, 5, 14, 16) {
		t.Errorf("pixel-aligned rect clip: mask %v, bounds %v", s.st.cm != nil, s.Clip())
	}
	// Empty and disjoint paths clip everything.
	s.ClipPath(&a)
	s.ClipPath(&Path{})
	s.FillRect(Rect{W: 40, H: 40}, RGB(0, 0, 0))
	if alphaSum(s) != 0 {
		t.Error("empty clip path let drawing through")
	}
	s.ResetClip()
	if s.st.cm != nil || s.Clip() != image.Rect(0, 0, 40, 40) {
		t.Error("ResetClip kept the path clip")
	}
}

func BenchmarkLinearGradient(b *testing.B) {
	s := NewSurface(512, 512)
	g := LinearGradient{Start: Pt(0, 0), End: Pt(512, 300), Stops: []Stop{{0, RGB(255, 0, 0)}, {1, RGB(0, 0, 255)}}}
	for i := 0; i < b.N; i++ {
		s.FillRect(Rect{W: 512, H: 512}, g)
	}
}

func BenchmarkRadialGradient(b *testing.B) {
	s := NewSurface(512, 512)
	g := Radial(Pt(256, 256), 256, Stop{0, RGB(255, 0, 0)}, Stop{1, RGB(0, 0, 255)})
	for i := 0; i < b.N; i++ {
		s.FillRect(Rect{W: 512, H: 512}, g)
	}
}

func BenchmarkClippedFill(b *testing.B) {
	s := NewSurface(512, 512)
	var c Path
	c.Ellipse(256, 256, 200, 200)
	s.ClipPath(&c)
	for i := 0; i < b.N; i++ {
		s.FillRect(Rect{W: 512, H: 512}, RGB(1, 2, 3))
	}
}

func TestGradientDither(t *testing.T) {
	// A slow ramp from 0 to 8 over 256 pixels: plain, it steps in bands
	// 32 pixels wide; dithered, each 4×4 cell averages the exact value.
	g := LinearGradient{Start: Pt(0, 0), End: Pt(256, 0), Stops: []Stop{{0, RGB(0, 0, 0)}, {1, RGB(8, 8, 8)}}}
	plain := NewSurface(256, 4)
	plain.FillRect(Rect{W: 256, H: 4}, g)
	g.Dither = true
	dith := NewSurface(256, 4)
	dith.FillRect(Rect{W: 256, H: 4}, g)
	var errPlain, errDith float64
	for x0 := 0; x0 < 256; x0 += 4 {
		want := 8 * (float64(x0) + 2) / 256
		var sp, sd float64
		for y := 0; y < 4; y++ {
			for x := x0; x < x0+4; x++ {
				sp += float64(plain.Pixel(x, y).G)
				sd += float64(dith.Pixel(x, y).G)
				if c := dith.Pixel(x, y); c.A != 255 || math.Abs(float64(c.G)-want) > 1 {
					t.Fatalf("dithered (%d,%d) = %v, want about %.2f", x, y, c, want)
				}
			}
		}
		errPlain = max(errPlain, math.Abs(sp/16-want))
		errDith = max(errDith, math.Abs(sd/16-want))
	}
	if errDith > 0.15 || errPlain < 0.3 {
		t.Errorf("cell mean error: dithered %.3f, plain %.3f", errDith, errPlain)
	}
	// Dithering never lifts a colour above its alpha.
	for _, g := range []Paint{
		RadialGradient{C1: Pt(20, 20), R1: 30, Stops: []Stop{{0, RGBA(255, 255, 255, 3)}, {1, RGBA(255, 0, 0, 0)}}, Dither: true},
		ConicGradient{Center: Pt(20, 20), Stops: []Stop{{0, RGBA(255, 255, 255, 3)}, {1, RGBA(9, 0, 255, 200)}}, Dither: true},
	} {
		s := NewSurface(40, 40)
		s.FillRect(Rect{W: 40, H: 40}, g)
		for i := 0; i < len(s.Pix); i += 4 {
			if a := s.Pix[i+3]; s.Pix[i] > a || s.Pix[i+1] > a || s.Pix[i+2] > a {
				t.Fatalf("%T: pixel %v above alpha", g, s.Pix[i:i+4])
			}
		}
	}
}
