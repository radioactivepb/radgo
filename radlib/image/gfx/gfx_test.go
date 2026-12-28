package gfx

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/bits"
	"math/rand"
	"testing"
)

// alphaSum returns the total coverage (sum of alpha / 255) of s.
func alphaSum(s *Surface) float64 {
	var t float64
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			t += float64(s.Pix[y*s.Stride+x*4+3]) / 255
		}
	}
	return t
}

func alphaAt(s *Surface, x, y int) uint8 { return s.Pix[y*s.Stride+x*4+3] }

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.4f, want %.4f ± %.4f", what, got, want, tol)
	}
}

var white = RGB(255, 255, 255)

func TestFillRectExact(t *testing.T) {
	s := NewSurface(20, 20)
	s.Clear(RGB(1, 2, 3))
	s.FillRect(Rect{2, 3, 5, 4}, RGB(80, 160, 255))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			want := RGB(1, 2, 3)
			if x >= 2 && x < 7 && y >= 3 && y < 7 {
				want = RGB(80, 160, 255)
			}
			if got := s.Pixel(x, y); got != want {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, got, want)
			}
		}
	}
	// Byte order is B, G, R, A.
	if got := s.Pix[(3*s.Stride + 2*4):][:4]; !bytes.Equal(got, []byte{255, 160, 80, 255}) {
		t.Fatalf("bytes = %v", got)
	}
}

func TestFillRectAntialiased(t *testing.T) {
	s := NewSurface(10, 10)
	s.FillRect(Rect{2.5, 2, 3, 4}, white)
	if a := alphaAt(s, 2, 3); a < 127 || a > 128 {
		t.Errorf("left edge alpha = %d, want ~128", a)
	}
	if a := alphaAt(s, 3, 3); a != 255 {
		t.Errorf("interior alpha = %d", a)
	}
	if a := alphaAt(s, 5, 3); a < 127 || a > 128 {
		t.Errorf("right edge alpha = %d, want ~128", a)
	}
	near(t, "area", alphaSum(s), 12, 0.02)
}

func TestCircleArea(t *testing.T) {
	for _, r := range []float64{3, 10.3, 40} {
		s := NewSurface(100, 100)
		s.Tolerance = 0.005 // keep flattening error out of the measurement
		var p Path
		s.Fill(p.Circle(50.2, 49.7, r), white)
		near(t, "circle area", alphaSum(s), math.Pi*r*r, 0.002*math.Pi*r*r+0.3)
	}
}

func TestArcMatchesCircle(t *testing.T) {
	a, b := NewSurface(60, 60), NewSurface(60, 60)
	var p, q Path
	a.Fill(p.Circle(30, 30, 20), white)
	b.Fill(q.Arc(30, 30, 20, 0, 2*math.Pi).Close(), white)
	near(t, "arc area", alphaSum(b), alphaSum(a), 1)
}

func TestFillRules(t *testing.T) {
	var p Path
	p.Circle(50, 50, 40).Circle(50, 50, 20) // same direction
	s := NewSurface(100, 100)
	s.Tolerance = 0.005
	s.Fill(&p, white)
	if a := alphaAt(s, 50, 50); a != 255 {
		t.Errorf("non-zero centre alpha = %d, want 255", a)
	}
	near(t, "non-zero area", alphaSum(s), math.Pi*1600, 10)

	p.Rule = EvenOdd
	s = NewSurface(100, 100)
	s.Tolerance = 0.005
	s.Fill(&p, white)
	if a := alphaAt(s, 50, 50); a != 0 {
		t.Errorf("even-odd centre alpha = %d, want 0", a)
	}
	near(t, "even-odd area", alphaSum(s), math.Pi*(1600-400), 10)
}

func TestClip(t *testing.T) {
	s := NewSurface(20, 20)
	s.Save()
	s.ClipRect(Rect{5, 5, 5, 5})
	s.FillRect(Rect{0, 0, 20, 20}, white)
	var p Path
	s.Fill(p.Circle(10, 10, 8), white)
	s.Restore()
	near(t, "clipped area", alphaSum(s), 25, 0.01)
	if s.Clip() != s.Bounds() {
		t.Errorf("clip not restored: %v", s.Clip())
	}
}

func TestPathLeftOfClip(t *testing.T) {
	// Edges far outside the surface must still give the right winding.
	s := NewSurface(20, 20)
	var p Path
	s.Fill(p.Rect(Rect{-1000, 2, 1010, 3}), white)
	near(t, "area", alphaSum(s), 30, 0.01)
	if alphaAt(s, 0, 3) != 255 || alphaAt(s, 9, 3) != 255 || alphaAt(s, 10, 3) != 0 {
		t.Error("wrong coverage for path extending off the left edge")
	}
	// A triangle with a sloped edge crossing x = 0.
	s = NewSurface(20, 20)
	p.Reset()
	s.Fill(p.MoveTo(-10, 0).LineTo(10, 20).LineTo(-10, 20).Close(), white)
	near(t, "triangle area", alphaSum(s), 50, 0.05)
}

func TestTransform(t *testing.T) {
	s := NewSurface(40, 40)
	s.Translate(10, 5)
	s.Scale(2, 3)
	s.FillRect(Rect{1, 1, 4, 2}, white) // device (12,8)-(20,14)
	near(t, "area", alphaSum(s), 48, 0.01)
	if alphaAt(s, 12, 8) != 255 || alphaAt(s, 11, 8) != 0 || alphaAt(s, 20, 13) != 0 {
		t.Error("transformed rect misplaced")
	}

	s = NewSurface(60, 60)
	s.Translate(30, 30)
	s.Rotate(math.Pi / 7)
	s.FillRect(Rect{-10, -10, 20, 20}, white)
	near(t, "rotated area", alphaSum(s), 400, 0.5)
}

func TestTransparentBlend(t *testing.T) {
	s := NewSurface(4, 4)
	s.Clear(RGB(0, 0, 255))
	s.FillRect(Rect{0, 0, 4, 4}, RGBA(255, 0, 0, 128))
	got := s.Pixel(1, 1)
	if got.A != 255 || got.R < 127 || got.R > 129 || got.B < 126 || got.B > 128 || got.G != 0 {
		t.Errorf("50%% red over blue = %v", got)
	}
}

func TestStrokeLine(t *testing.T) {
	var p Path
	p.MoveTo(10, 10).LineTo(30, 10)

	s := NewSurface(40, 20)
	s.Stroke(&p, StrokeStyle{Width: 2}, white)
	near(t, "butt area", alphaSum(s), 40, 0.01)
	if alphaAt(s, 10, 9) != 255 || alphaAt(s, 29, 10) != 255 || alphaAt(s, 9, 10) != 0 || alphaAt(s, 30, 10) != 0 {
		t.Error("butt stroke misplaced")
	}

	s = NewSurface(40, 20)
	s.Stroke(&p, StrokeStyle{Width: 2, Cap: SquareCap}, white)
	near(t, "square area", alphaSum(s), 44, 0.01)

	s = NewSurface(40, 20)
	s.Tolerance = 0.005
	s.Stroke(&p, StrokeStyle{Width: 2, Cap: RoundCap}, white)
	near(t, "round area", alphaSum(s), 40+math.Pi, 0.1)

	s = NewSurface(40, 20)
	s.Stroke(&p, StrokeStyle{}, white)             // default width 1 straddles rows 9 and 10
	near(t, "hairline area", alphaSum(s), 20, 0.1) // 0.5 coverage rounds up to 128
}

func TestStrokeJoins(t *testing.T) {
	var p Path
	p.Rect(Rect{10, 10, 20, 20})
	for _, c := range []struct {
		join Join
		area float64
	}{
		{MiterJoin, 24*24 - 16*16},
		{BevelJoin, 24*24 - 16*16 - 4*2},             // each corner loses a 2×2/2 triangle
		{RoundJoin, 24*24 - 16*16 - 4*4 + 4*math.Pi}, // corners become quarter circles
	} {
		s := NewSurface(40, 40)
		s.Tolerance = 0.005
		s.Stroke(&p, StrokeStyle{Width: 4, Join: c.join}, white)
		near(t, fmt.Sprintf("join %d area", c.join), alphaSum(s), c.area, 0.3)
	}
}

func TestStrokeOverlapNoDoubleBlend(t *testing.T) {
	// A self-crossing stroke with translucent paint must not be darker
	// where it overlaps itself.
	var p Path
	p.MoveTo(5, 5).LineTo(35, 35).LineTo(35, 5).LineTo(5, 35)
	s := NewSurface(40, 40)
	s.Stroke(&p, StrokeStyle{Width: 4, Join: RoundJoin}, RGBA(255, 255, 255, 100))
	if a, b := alphaAt(s, 20, 20), alphaAt(s, 10, 10); a != b || a != 100 {
		t.Errorf("crossing alpha %d, elsewhere %d, want both 100", a, b)
	}
}

func TestDrawImage(t *testing.T) {
	src := NewSurface(4, 4)
	src.Clear(RGB(200, 100, 50))
	src.FillRect(Rect{0, 0, 2, 4}, RGBA(0, 0, 255, 0)) // left half transparent: Fill blends, so it stays
	src.ResetClip()
	src.Save()
	src.ClipRect(Rect{0, 0, 2, 4})
	src.Clear(Transparent)
	src.Restore()

	s := NewSurface(20, 20)
	s.DrawImage(src, Rect{3, 3, 4, 4}) // 1:1 blit
	if s.Pixel(5, 3) != RGB(200, 100, 50) || s.Pixel(4, 3).A != 0 {
		t.Errorf("blit: %v %v", s.Pixel(5, 3), s.Pixel(4, 3))
	}
	near(t, "blit area", alphaSum(s), 8, 0.01)

	s = NewSurface(20, 20)
	s.DrawImage(src, Rect{0, 0, 16, 16}) // 4x scale
	near(t, "scaled area", alphaSum(s), 128, 2)
	if got := s.Pixel(14, 8); got != RGB(200, 100, 50) {
		t.Errorf("scaled interior = %v", got)
	}

	s = NewSurface(40, 40)
	s.Translate(20, 20)
	s.Rotate(math.Pi / 5)
	full := NewSurface(5, 5)
	full.Clear(white)
	s.DrawImage(full, Rect{-5, -5, 10, 10})
	near(t, "rotated image area", alphaSum(s), 100, 1)
}

func TestImageInterop(t *testing.T) {
	s := NewSurface(8, 8)
	s.Clear(RGBA(10, 20, 30, 255))
	s.FillRect(Rect{0, 0, 4, 4}, RGBA(255, 0, 0, 128))
	var buf bytes.Buffer
	if err := png.Encode(&buf, s); err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	back := FromImage(img)
	if !bytes.Equal(back.Pix, s.Pix) {
		t.Error("PNG round trip changed pixels")
	}
}

func TestSurfaceFromSharedMemory(t *testing.T) {
	buf := make([]byte, 64*10)
	s := NewSurfaceFrom(buf, 10, 10, 64) // padded stride
	s.Clear(white)
	for y := 0; y < 10; y++ {
		if buf[y*64+40] != 0 {
			t.Fatal("wrote into stride padding")
		}
	}
	near(t, "area", alphaSum(s), 100, 0)
}

func TestNoPanicOnHostileInput(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	vals := []float64{0, -1e9, 1e9, math.NaN(), math.Inf(1), math.Inf(-1), 1e-9}
	pick := func() float64 {
		if rng.Intn(4) == 0 {
			return vals[rng.Intn(len(vals))]
		}
		return rng.Float64()*80 - 20
	}
	s := NewSurface(40, 40)
	for i := 0; i < 2000; i++ {
		var p Path
		if rng.Intn(2) == 0 {
			p.Rule = EvenOdd
		}
		for j := rng.Intn(6); j >= 0; j-- {
			switch rng.Intn(5) {
			case 0:
				p.MoveTo(pick(), pick())
			case 1:
				p.LineTo(pick(), pick())
			case 2:
				p.QuadTo(pick(), pick(), pick(), pick())
			case 3:
				p.CubicTo(pick(), pick(), pick(), pick(), pick(), pick())
			case 4:
				p.Close()
			}
		}
		s.SetTransform(Affine{pick() / 10, pick() / 100, pick() / 100, pick() / 10, pick(), pick()})
		s.Fill(&p, RGBA(uint8(i), 50, 90, uint8(i*7)))
		s.Stroke(&p, StrokeStyle{Width: pick() / 4, Join: Join(i % 3), Cap: Cap(i % 3)}, white)
	}
}

func BenchmarkFillCircle(b *testing.B) {
	s := NewSurface(512, 512)
	var p Path
	p.Circle(256, 256, 200)
	for i := 0; i < b.N; i++ {
		s.Fill(&p, RGBA(80, 160, 255, 200))
	}
}

func BenchmarkFillRectFast(b *testing.B) {
	s := NewSurface(1920, 1080)
	for i := 0; i < b.N; i++ {
		s.FillRect(Rect{0, 0, 1920, 1080}, RGB(30, 30, 30))
	}
}

func BenchmarkStrokePolyline(b *testing.B) {
	s := NewSurface(512, 512)
	var p Path
	rng := rand.New(rand.NewSource(1))
	p.MoveTo(256, 256)
	for i := 0; i < 50; i++ {
		p.LineTo(rng.Float64()*512, rng.Float64()*512)
	}
	for i := 0; i < b.N; i++ {
		s.Stroke(&p, StrokeStyle{Width: 3, Join: RoundJoin}, white)
	}
}

func TestSetAntialias(t *testing.T) {
	s := NewSurface(10, 10)
	s.SetAntialias(false)
	s.Fill(NewPath().Rect(Rect{X: 2.3, Y: 2.6, W: 5, H: 0.4}), RGB(0, 0, 0))
	s.Fill(NewPath().Rect(Rect{X: 2.3, Y: 5.2, W: 5, H: 0.6}), RGB(0, 0, 0))
	for x := 0; x < 10; x++ {
		for y := 0; y < 10; y++ {
			_, _, _, a := s.At(x, y).RGBA()
			want := uint32(0)
			if y == 5 && x >= 3 && x < 7 { // edge pixels are under half covered
				want = 0xffff
			}
			if a != want {
				t.Fatalf("(%d,%d) alpha %x, want %x", x, y, a, want)
			}
		}
	}
	s.Save()
	s.SetAntialias(true)
	s.Restore()
	if !s.st.aliased {
		t.Error("Restore lost the setting")
	}
}

func TestRectContains(t *testing.T) {
	r := Rect{X: 10, Y: 20, W: 30, H: 40}
	for _, c := range []struct {
		p    Point
		want bool
	}{
		{Pt(10, 20), true}, {Pt(39.9, 59.9), true}, {Pt(25, 40), true},
		{Pt(40, 30), false}, {Pt(20, 60), false}, {Pt(9.9, 30), false}, {Pt(20, 19.9), false},
	} {
		if got := r.Contains(c.p); got != c.want {
			t.Errorf("Contains(%v) = %v", c.p, got)
		}
	}
	if (Rect{X: 1, Y: 1}).Contains(Pt(1, 1)) || (Rect{W: -5, H: 5}).Contains(Pt(-1, 1)) {
		t.Error("empty rect contains a point")
	}
	// Adjacent rectangles share no point.
	a, b := Rect{W: 10, H: 10}, Rect{X: 10, W: 10, H: 10}
	if a.Contains(Pt(10, 5)) == b.Contains(Pt(10, 5)) {
		t.Error("shared edge")
	}
}

// TestFillHugeCoordinates checks that a vertex far beyond the surface does
// not bend the edges that run to it: the wedge below must cover the same
// pixels whether its far vertex is a million pixels away or 1e300.
func TestFillHugeCoordinates(t *testing.T) {
	var ref *Surface
	for _, big := range []float64{1e6, 1e9, 1e10, 1e12, 1e15, 1e30, 1e300, 1.7e308} {
		for _, mirror := range []bool{false, true} {
			s := NewSurface(100, 100)
			var p Path
			if mirror {
				s.Translate(100, 0)
				s.Scale(-1, 1)
			}
			// Edges y = x/2 and y = x/2 + 100 (bent only by 100x/big).
			p.MoveTo(0, 0).LineTo(big, big/2).LineTo(0, 100).Close()
			s.Fill(&p, RGB(255, 0, 0))
			if mirror {
				continue
			}
			if ref == nil {
				ref = s
				for _, c := range []struct {
					x, y int
					in   bool
				}{{50, 40, true}, {90, 10, false}, {10, 90, true}, {95, 30, false}} {
					if got := s.Pixel(c.x, c.y).A == 255; got != c.in {
						t.Fatalf("big=%g: pixel (%d,%d) covered=%v, want %v", big, c.x, c.y, got, c.in)
					}
				}
				continue
			}
			diff := 0
			for y := 0; y < 100; y++ {
				for x := 0; x < 100; x++ {
					a, b := int(s.Pixel(x, y).A), int(ref.Pixel(x, y).A)
					if a-b > 8 || b-a > 8 {
						diff++
					}
				}
			}
			if diff > 0 {
				t.Errorf("big=%g: %d pixels differ from the 1e6 rendering", big, diff)
			}
		}
	}
	// A diagonal through the surface with both ends near MaxFloat64:
	// x1-x0 and y1-y0 overflow if computed naively.
	const M = 1.7e308
	s := NewSurface(100, 100)
	var p Path
	p.MoveTo(-M, -M).LineTo(M, M).LineTo(0, 100).Close()
	s.Fill(&p, RGB(255, 0, 0))
	if s.Pixel(50, 70).A != 255 || s.Pixel(50, 40).A != 0 {
		t.Errorf("diagonal strip wrong: (50,70)=%d (50,40)=%d", s.Pixel(50, 70).A, s.Pixel(50, 40).A)
	}
}

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: no panic", name)
		}
	}()
	f()
}

// TestSurfaceSizeOverflow checks that dimensions whose byte size wraps
// around int are refused instead of giving a tiny buffer for a huge surface.
func TestSurfaceSizeOverflow(t *testing.T) {
	n := 1 << (bits.UintSize/2 - 1) // n*n*4 == 1<<UintSize == 0 (mod 2^UintSize)
	mustPanic(t, "NewSurface", func() { NewSurface(n, n) })
	mustPanic(t, "NewSurfaceFrom", func() { NewSurfaceFrom(nil, n, n, n*4) })
	mustPanic(t, "NewSurfaceFrom stride", func() { NewSurfaceFrom(make([]byte, 16), 1, 3, math.MaxInt/2) })
	mustPanic(t, "NewSurfaceFrom width", func() { NewSurfaceFrom(make([]byte, 16), math.MaxInt/2, 1, 4) })
	s := NewSurfaceFrom(make([]byte, 16), 1, 1, 4) // still fine
	if s.W != 1 || s.H != 1 {
		t.Error("small surface changed")
	}
}

// TestDrawMaskFarOffsets draws masks at offsets whose sum with the mask
// origin wraps a 32-bit int; that used to index the mask out of range.
func TestDrawMaskFarOffsets(t *testing.T) {
	var p Path
	p.Rect(Rect{-5, -5, 10, 10})
	m := RasterizeMask(&p, Identity, 0)
	vals := []int{math.MinInt, math.MinInt32, -1 << 30, -1, 0, 1, 1 << 30, math.MaxInt32 - 3, math.MaxInt32, math.MaxInt}
	for _, x := range vals {
		for _, y := range vals {
			s := NewSurface(16, 16)
			s.DrawMask(m, x, y, RGB(1, 2, 3))
		}
	}
	s := NewSurface(16, 16)
	s.DrawMask(m, 8, 8, RGB(1, 2, 3))
	if s.Pixel(8, 8).A != 255 {
		t.Error("mask not drawn at its place")
	}
}

func TestCirclePolyHugeRadius(t *testing.T) {
	// tol/r is far below float64 epsilon, so acos(1-tol/r) is 0.
	for _, r := range []float64{1e17, 1e30, 1e300} {
		if n := len(circlePoly(Pt(0, 0), r, 0.1, maxCirclePts)); n != maxCirclePts {
			t.Errorf("r=%g: %d points, want %d", r, n, maxCirclePts)
		}
	}
	if n := len(circlePoly(Pt(0, 0), 1, 0.1, maxCirclePts)); n < 8 || n >= maxCirclePts {
		t.Errorf("r=1: %d points", n)
	}
}

func TestFromNRGBA(t *testing.T) {
	big := image.NewNRGBA(image.Rect(-3, 5, 260, 300))
	for i := range big.Pix {
		big.Pix[i] = byte(i * i >> 5)
	}
	img := big.SubImage(image.Rect(0, 10, 256, 266)).(*image.NRGBA)
	for y := range 256 {
		for x := range 256 { // each colour with each alpha
			img.SetNRGBA(x, 10+y, color.NRGBA{R: byte(x), G: byte(255 - x), B: byte(x ^ y), A: byte(y)})
		}
	}
	got, want := FromImage(img), FromImage(struct{ image.Image }{img})
	if !bytes.Equal(got.Pix, want.Pix) || got.W != 256 || got.H != 256 {
		t.Error("the quick way gives other pixels")
	}
	FromImage(&image.NRGBA{}) // an empty one
}

func BenchmarkFromNRGBA(b *testing.B) {
	img := image.NewNRGBA(image.Rect(0, 0, 1920, 200))
	for i := range img.Pix {
		img.Pix[i] = byte(i >> 4)
	}
	for b.Loop() {
		FromImage(img)
	}
}
