package gfx

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"runtime"
	"testing"
)

// randMaskPath returns a random path of lines, curves, ellipses and
// rounded rectangles with coordinates in [lo, hi), sometimes even-odd.
func randMaskPath(r *rand.Rand, lo, hi float64) *Path {
	f := func() float64 { return lo + r.Float64()*(hi-lo) }
	p := NewPath()
	switch r.IntN(4) {
	case 0:
		p.Ellipse(f(), f(), 0.5+r.Float64()*(hi-lo)/3, 0.5+r.Float64()*(hi-lo)/3)
	case 1:
		x, y := f(), f()
		p.RoundRect(Rect{x, y, r.Float64() * (hi - x), r.Float64() * (hi - y)}, r.Float64()*6)
	default:
		for k := 0; k < 1+r.IntN(3); k++ {
			p.MoveTo(f(), f())
			for j := 0; j < 2+r.IntN(6); j++ {
				switch r.IntN(3) {
				case 0:
					p.LineTo(f(), f())
				case 1:
					p.QuadTo(f(), f(), f(), f())
				default:
					p.CubicTo(f(), f(), f(), f(), f(), f())
				}
			}
			p.Close()
		}
	}
	if r.IntN(2) == 0 {
		p.Rule = EvenOdd
	}
	return p
}

// randHugePath returns a path far past RasterizeMask's 16384 pixel
// limit whose edges still cross [0, 40)²: lines and curves between
// points a million pixels out and points near the origin.
func randHugePath(r *rand.Rand) *Path {
	far := func() float64 { return (r.Float64()*2 - 1) * 1e6 }
	near := func() float64 { return -10 + r.Float64()*60 }
	pt := func() (float64, float64) {
		if r.IntN(2) == 0 {
			return far(), far()
		}
		return near(), near()
	}
	p := NewPath()
	p.MoveTo(pt())
	for range 3 + r.IntN(5) {
		x, y := pt()
		if r.IntN(3) == 0 {
			cx, cy := pt()
			p.QuadTo(cx, cy, x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	p.Close()
	if r.IntN(2) == 0 {
		p.Rule = EvenOdd
	}
	return p
}

// randAffine returns identity, a scale, or a rotation and scale about
// the middle of [0, 64).
func randAffine(r *rand.Rand) Affine {
	switch r.IntN(3) {
	case 0:
		return Identity
	case 1:
		return Scale(0.5+r.Float64()*2, 0.5+r.Float64()*2)
	}
	return Translate(-32, -32).Then(Rotate(r.Float64() * 2 * math.Pi)).Then(Translate(32, 32))
}

func sameMask(a, b *Mask) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.W == b.W && a.H == b.H && a.X == b.X && a.Y == b.Y && a.Stride == b.Stride &&
		bytes.Equal(a.Pix[:a.Stride*a.H], b.Pix[:b.Stride*b.H])
}

func maskString(m *Mask) string {
	if m == nil {
		return "nil"
	}
	return fmt.Sprintf("%dx%d at (%d,%d)", m.W, m.H, m.X, m.Y)
}

// TestRasterizeClipInside checks that a path lying inside the clip gives
// exactly RasterizeMask's mask, from RasterizeMaskClip and from a
// Rasterizer reused (with one dst) across paths of every size, so stale
// buffers never leak into the next mask.
func TestRasterizeClipInside(t *testing.T) {
	var z Rasterizer
	var dst Mask
	n := 2000
	if testing.Short() {
		n = 300
	}
	for seed := range uint64(n) {
		r := rand.New(rand.NewPCG(seed, 176))
		p := randMaskPath(r, -20, 84)
		m := randAffine(r)
		tol := []float64{0, 0.05, 1}[r.IntN(3)]
		want := RasterizeMask(p, m, tol)
		clip := image.Rect(-1000, -1000, 1000, 1000)
		if want != nil {
			// A clip that holds the mask, sometimes exactly.
			clip = image.Rect(want.X, want.Y, want.X+want.W, want.Y+want.H)
			if r.IntN(2) == 0 {
				clip = clip.Inset(-r.IntN(20))
			}
		}
		if got := RasterizeMaskClip(p, m, tol, clip); !sameMask(got, want) {
			t.Fatalf("seed %d: RasterizeMaskClip %s, RasterizeMask %s or different pixels", seed, maskString(got), maskString(want))
		}
		if got := z.Rasterize(&dst, p, m, tol); !sameMask(got, want) || (got != nil && got != &dst) {
			t.Fatalf("seed %d: Rasterize %s, want %s", seed, maskString(got), maskString(want))
		}
		if got := z.RasterizeClip(&dst, p, m, tol, clip); !sameMask(got, want) {
			t.Fatalf("seed %d: RasterizeClip %s, want %s", seed, maskString(got), maskString(want))
		}
		if got := z.Rasterize(nil, p, m, tol); !sameMask(got, want) {
			t.Fatalf("seed %d: Rasterize(nil) %s, want %s", seed, maskString(got), maskString(want))
		}
	}
}

// TestRasterizeClipMatchesFill checks that a clipped mask is the
// coverage Fill gives on a surface whose bounds are the clip, bit for
// bit, for paths that the clip cuts: huge ones and ordinary ones.
func TestRasterizeClipMatchesFill(t *testing.T) {
	var z Rasterizer
	var dst Mask
	n := 600
	if testing.Short() {
		n = 100
	}
	partial := 0 // huge paths whose edges show in the clip
	for seed := range uint64(n) {
		r := rand.New(rand.NewPCG(seed, 1760))
		w, h := 1+r.IntN(40), 1+r.IntN(40)
		p := randMaskPath(r, -30, 70)
		if seed%2 == 0 {
			p = randHugePath(r)
		}
		m := randAffine(r)
		s := NewSurface(w, h)
		s.Concat(m)
		s.Fill(p, RGB(255, 255, 255))
		got := z.RasterizeClip(&dst, p, m, 0, image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				var c uint8
				if got != nil && image.Pt(x, y).In(image.Rect(got.X, got.Y, got.X+got.W, got.Y+got.H)) {
					c = got.Pix[(y-got.Y)*got.Stride+x-got.X]
				}
				if seed%2 == 0 && c != 0 && c != 255 {
					partial++
				}
				if a := s.Pixel(x, y).A; a != c {
					t.Fatalf("seed %d (%dx%d): pixel (%d,%d) mask %d, Fill %d (mask %s)", seed, w, h, x, y, c, a, maskString(got))
				}
			}
		}
	}
	if partial < n {
		t.Errorf("only %d partly covered pixels from huge paths; the test no longer reaches their edges", partial)
	}
}

// TestRasterizeClipCut checks pixels of a mask the clip cuts against
// RasterizeMask's: the frame differs, so they may round differently, but
// by no more than one level.
func TestRasterizeClipCut(t *testing.T) {
	worst := 0
	for seed := range uint64(1000) {
		r := rand.New(rand.NewPCG(seed, 17600))
		p := randMaskPath(r, -20, 84)
		m := randAffine(r)
		full := RasterizeMask(p, m, 0)
		if full == nil {
			continue
		}
		x0, y0 := full.X+r.IntN(full.W), full.Y+r.IntN(full.H)
		clip := image.Rect(x0, y0, x0+1+r.IntN(full.W), y0+1+r.IntN(full.H))
		got := RasterizeMaskClip(p, m, 0, clip)
		fb := image.Rect(full.X, full.Y, full.X+full.W, full.Y+full.H)
		if want := fb.Intersect(clip); got == nil || image.Rect(got.X, got.Y, got.X+got.W, got.Y+got.H) != want {
			t.Fatalf("seed %d: mask %s, want bounds %v", seed, maskString(got), want)
		}
		for y := got.Y; y < got.Y+got.H; y++ {
			for x := got.X; x < got.X+got.W; x++ {
				a := int(got.Pix[(y-got.Y)*got.Stride+x-got.X])
				b := int(full.Pix[(y-full.Y)*full.Stride+x-full.X])
				d := max(a-b, b-a)
				worst = max(worst, d)
				if d > 1 {
					t.Fatalf("seed %d: pixel (%d,%d) %d, RasterizeMask %d", seed, x, y, a, b)
				}
			}
		}
	}
	t.Logf("largest difference: %d", worst)
}

// TestRasterizeClipHuge fills paths far larger than RasterizeMask's
// 16384 pixel limit into small clips: full coverage inside, exact
// partial coverage at edges that cross the clip, and nil only when the
// path misses it.
func TestRasterizeClipHuge(t *testing.T) {
	clip := image.Rect(100, -40, 120, -20) // a 20x20 cell
	huge := NewPath().Rect(Rect{-1e7, -1e7, 2e7, 2e7})
	if RasterizeMask(huge, Identity, 0) != nil {
		t.Fatal("RasterizeMask no longer refuses a huge path; update this test")
	}
	// check wants the mask to cover the clip, or bounds when given.
	check := func(name string, m *Mask, want func(x, y int) uint8, bounds ...image.Rectangle) {
		t.Helper()
		b := clip
		if len(bounds) > 0 {
			b = bounds[0]
		}
		if m == nil || image.Rect(m.X, m.Y, m.X+m.W, m.Y+m.H) != b || m.Stride != m.W || len(m.Pix) != m.W*m.H {
			t.Fatalf("%s: mask %s, want %v", name, maskString(m), b)
		}
		for y := range m.H {
			for x := range m.W {
				if got, w := m.Pix[y*m.Stride+x], want(m.X+x, m.Y+y); got != w {
					t.Fatalf("%s: pixel (%d,%d) = %d, want %d", name, m.X+x, m.Y+y, got, w)
				}
			}
		}
	}
	full := func(x, y int) uint8 { return 255 }
	check("rect", RasterizeMaskClip(huge, Identity, 0, clip), full)

	// Rotated 30 degrees about a far point, then a huge circle: still
	// wholly covering the cell.
	check("rotated", RasterizeMaskClip(huge, Rotate(math.Pi/6).Then(Translate(5e6, 3e6)), 0, clip), full)
	check("circle", RasterizeMaskClip(NewPath().Circle(110, -30, 1e8), Identity, 0, clip), full)

	// A huge rect whose right and bottom edges cut the cell at quarter
	// pixels: column 110 is 3/4 covered, row -25 is 1/2 covered.
	edge := NewPath().Rect(Rect{-1e7, -1e7, 1e7 + 110.75, 1e7 - 24.5})
	check("edges", RasterizeMaskClip(edge, Identity, 0, clip), func(x, y int) uint8 {
		cx, cy := 1.0, 1.0
		if x == 110 {
			cx = 0.75
		} else if x > 110 {
			cx = 0
		}
		if y == -25 {
			cy = 0.5
		} else if y > -25 {
			cy = 0
		}
		return uint8(cx*cy*255 + 0.5)
	}, image.Rect(100, -40, 111, -24))

	// A huge even-odd ring whose hole holds the cell, and paths that
	// miss it, cover nothing.
	ring := NewPath().Rect(Rect{-1e7, -1e7, 2e7, 2e7}).Rect(Rect{0, -1000, 1000, 2000})
	ring.Rule = EvenOdd
	var z Rasterizer
	dst := Mask{Pix: make([]uint8, 7, 500), W: 3, H: 2, Stride: 3, X: 9, Y: 9}
	for name, p := range map[string]*Path{
		"hole":    ring,
		"left":    NewPath().Rect(Rect{-1e7, -1e7, 1e7 + 100, 2e7}),
		"above":   NewPath().Rect(Rect{-1e7, -1e7, 2e7, 1e7 - 40}),
		"nil":     nil,
		"empty":   NewPath(),
		"no area": NewPath().MoveTo(0, 0).LineTo(1e9, 0).Close(),
	} {
		got := z.RasterizeClip(&dst, p, Identity, 0, clip)
		if name == "hole" {
			if got == nil {
				t.Fatalf("hole: nil, want an empty mask over the clip")
			}
			check(name, got, func(x, y int) uint8 { return 0 })
			continue
		}
		if got != nil {
			t.Fatalf("%s: mask %s, want nil", name, maskString(got))
		}
		if dst.W != 0 || dst.H != 0 || dst.Stride != 0 || len(dst.Pix) != 0 || cap(dst.Pix) < 500 {
			t.Fatalf("%s: dst left as %+v (cap %d), want empty with its capacity", name, dst, cap(dst.Pix))
		}
	}
	if m := RasterizeMaskClip(huge, Identity, 0, image.Rectangle{}); m != nil {
		t.Errorf("empty clip: mask %s, want nil", maskString(m))
	}

	// The limit applies to the part inside the clip.
	if m := RasterizeMaskClip(huge, Identity, 0, image.Rect(0, 0, 1<<14, 1)); m == nil || m.W != 1<<14 {
		t.Errorf("clip 16384 wide: mask %s, want 16384x1", maskString(m))
	}
	if m := RasterizeMaskClip(huge, Identity, 0, image.Rect(0, 0, 1<<14+1, 1)); m != nil {
		t.Errorf("clip 16385 wide: mask %s, want nil", maskString(m))
	}
}

// TestRasterizeClipBounded checks that memory follows the clip, not the
// path: a path ten million pixels across fills a 20x20 cell with a few
// kilobytes, and a warm Rasterizer allocates nothing.
func TestRasterizeClipBounded(t *testing.T) {
	clip := image.Rect(0, 0, 20, 20)
	p := NewPath().Circle(10, 1e7, 1e7-5) // edge crosses the cell
	p.Rect(Rect{-1e7, -1e7, 2e7, 1e7})
	var z Rasterizer
	var dst Mask
	if z.RasterizeClip(&dst, p, Identity, 0, clip) == nil {
		t.Fatal("nil mask")
	}
	if n := cap(z.r.acc); n > (clip.Dx()+2)*clip.Dy() {
		t.Errorf("accumulator holds %d cells, want at most %d", n, (clip.Dx()+2)*clip.Dy())
	}
	if n := cap(dst.Pix); n > clip.Dx()*clip.Dy() {
		t.Errorf("mask holds %d bytes, want %d", n, clip.Dx()*clip.Dy())
	}
	if a := testing.AllocsPerRun(20, func() { z.RasterizeClip(&dst, p, Identity, 0, clip) }); a != 0 {
		t.Errorf("warm RasterizeClip: %v allocations, want 0", a)
	}
	if a := testing.AllocsPerRun(20, func() { z.Rasterize(&dst, NewPath().Circle(8, 8, 6), Identity, 0) }); a > 5 {
		// NewPath and the circle's own slices; the rasterizing allocates none.
		t.Errorf("warm Rasterize: %v allocations", a)
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	m := RasterizeMaskClip(p, Identity, 0, clip)
	runtime.ReadMemStats(&after)
	if m == nil {
		t.Fatal("nil mask")
	}
	// The flattened circle (at most a few thousand points) dominates;
	// the old full-size mask would be terabytes.
	if b := after.TotalAlloc - before.TotalAlloc; b > 256<<10 {
		t.Errorf("RasterizeMaskClip allocated %d bytes for a 20x20 clip", b)
	}
}

// benchGlyph is a glyph-sized outline: an "e"-like ring with a bar and a
// curved tail, about 12x14 pixels.
func benchGlyph() *Path {
	p := NewPath()
	p.MoveTo(12.5, 7.2)
	p.CubicTo(12.5, 3.4, 10.2, 1, 6.7, 1)
	p.CubicTo(3.1, 1, 0.6, 3.8, 0.6, 7.6)
	p.CubicTo(0.6, 11.6, 3.2, 14.2, 7, 14.2)
	p.CubicTo(9.4, 14.2, 11.2, 13.2, 12.3, 11.4)
	p.LineTo(10.8, 10.5)
	p.CubicTo(9.9, 11.9, 8.7, 12.6, 7, 12.6)
	p.CubicTo(4.4, 12.6, 2.6, 10.8, 2.4, 8.1)
	p.LineTo(12.5, 8.1)
	p.Close()
	p.MoveTo(2.5, 6.6)
	p.CubicTo(2.9, 4.2, 4.5, 2.6, 6.7, 2.6)
	p.CubicTo(9, 2.6, 10.5, 4.1, 10.7, 6.6)
	p.Close()
	return p
}

func BenchmarkRasterizeMask(b *testing.B) {
	p := benchGlyph()
	b.ReportAllocs()
	for b.Loop() {
		RasterizeMask(p, Translate(0.3, 0.6), 0)
	}
}

func BenchmarkRasterizerReuse(b *testing.B) {
	p := benchGlyph()
	var z Rasterizer
	var dst Mask
	b.ReportAllocs()
	for b.Loop() {
		z.Rasterize(&dst, p, Translate(0.3, 0.6), 0)
	}
}

// BenchmarkRasterizeMaskClipHuge fills a 20x20 cell from a background
// rect a million pixels across, as a clipped COLRv1 layer does.
func BenchmarkRasterizeMaskClipHuge(b *testing.B) {
	p := NewPath().Rect(Rect{-1e6, -1e6, 2e6, 2e6})
	clip := image.Rect(0, 0, 20, 20)
	b.ReportAllocs()
	for b.Loop() {
		RasterizeMaskClip(p, Rotate(0.1), 0, clip)
	}
}

func BenchmarkRasterizerReuseClipHuge(b *testing.B) {
	p := NewPath().Rect(Rect{-1e6, -1e6, 2e6, 2e6})
	clip := image.Rect(0, 0, 20, 20)
	var z Rasterizer
	var dst Mask
	b.ReportAllocs()
	for b.Loop() {
		z.RasterizeClip(&dst, p, Rotate(0.1), 0, clip)
	}
}
