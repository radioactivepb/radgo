package gfx

import (
	"math"
	"math/rand"
	"testing"
)

// randomSurface fills a w×h surface with random premultiplied pixels
// (colour no more than alpha), or opaque ones when opaque is set.
func randomSurface(w, h int, seed int64, opaque bool) *Surface {
	rng := rand.New(rand.NewSource(seed))
	s := NewSurface(w, h)
	for i := 0; i < len(s.Pix); i += 4 {
		a := 255
		if !opaque {
			a = rng.Intn(256)
		}
		for k := 0; k < 3; k++ {
			s.Pix[i+k] = uint8(rng.Intn(a + 1))
		}
		s.Pix[i+3] = uint8(a)
	}
	return s
}

func checkerboard(n, cell int) *Surface {
	s := NewSurface(n, n)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			v := uint8(0)
			if (x/cell+y/cell)%2 == 0 {
				v = 255
			}
			i := y*s.Stride + x*4
			s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3] = v, v, v, 255
		}
	}
	return s
}

// refArea is an independent float64 area-average resize: each output
// pixel is the mean of the source over its footprint, with every source
// pixel weighted by its exact overlap (2D, not separable).
func refArea(src *Surface, w, h int) [][4]float64 {
	out := make([][4]float64, w*h)
	sx, sy := float64(src.W)/float64(w), float64(src.H)/float64(h)
	for oy := 0; oy < h; oy++ {
		y0, y1 := float64(oy)*sy, float64(oy+1)*sy
		for ox := 0; ox < w; ox++ {
			x0, x1 := float64(ox)*sx, float64(ox+1)*sx
			var acc [4]float64
			var tot float64
			for y := int(y0); y < src.H && float64(y) < y1; y++ {
				oyl := math.Min(y1, float64(y+1)) - math.Max(y0, float64(y))
				for x := int(x0); x < src.W && float64(x) < x1; x++ {
					oxl := math.Min(x1, float64(x+1)) - math.Max(x0, float64(x))
					wgt := oxl * oyl
					if wgt <= 0 {
						continue
					}
					p := src.Pix[y*src.Stride+x*4:]
					for k := 0; k < 4; k++ {
						acc[k] += wgt * float64(p[k])
					}
					tot += wgt
				}
			}
			for k := range acc {
				acc[k] /= tot
			}
			out[oy*w+ox] = acc
		}
	}
	return out
}

func TestResampleAreaExactIntegerRatios(t *testing.T) {
	for _, tc := range []struct{ n, f int }{{8, 2}, {16, 4}, {32, 8}, {9, 3}, {20, 5}} {
		for _, opaque := range []bool{true, false} {
			src := randomSurface(tc.n, tc.n, int64(tc.n*tc.f), opaque)
			m := tc.n / tc.f
			got := Resize(src, m, m, ResampleArea)
			for oy := 0; oy < m; oy++ {
				for ox := 0; ox < m; ox++ {
					for k := 0; k < 4; k++ {
						sum := 0
						for y := oy * tc.f; y < (oy+1)*tc.f; y++ {
							for x := ox * tc.f; x < (ox+1)*tc.f; x++ {
								sum += int(src.Pix[y*src.Stride+x*4+k])
							}
						}
						mean := float64(sum) / float64(tc.f*tc.f)
						g := float64(got.Pix[oy*got.Stride+ox*4+k])
						// Powers of two are exact in float32; other
						// factors may round a mean of exactly .5 either way.
						tol := 0.0
						if tc.f&(tc.f-1) != 0 {
							tol = 0.5 + 1e-3
						}
						if want := math.Floor(mean + 0.5); math.Abs(g-want) > tol {
							t.Fatalf("n=%d f=%d opaque=%v (%d,%d)[%d] = %v, block mean %v", tc.n, tc.f, opaque, ox, oy, k, g, mean)
						}
					}
				}
			}
		}
	}
}

func TestResampleAreaMatchesReference(t *testing.T) {
	// 136 to 20 is an emoji strike drawn in a terminal cell.
	for _, tc := range []struct{ sw, sh, w, h int }{{136, 128, 20, 19}, {50, 37, 17, 11}, {64, 64, 63, 30}} {
		src := randomSurface(tc.sw, tc.sh, int64(tc.sw), false)
		got := Resize(src, tc.w, tc.h, ResampleArea)
		ref := refArea(src, tc.w, tc.h)
		for i, want := range ref {
			for k := 0; k < 4; k++ {
				g := float64(got.Pix[(i/tc.w)*got.Stride+(i%tc.w)*4+k])
				if math.Abs(g-want[k]) > 1 {
					t.Fatalf("%dx%d->%dx%d pixel %d[%d] = %v, reference %v", tc.sw, tc.sh, tc.w, tc.h, i, k, g, want[k])
				}
			}
		}
	}
}

// spread returns the range of the green channel over the image.
func spread(s *Surface) (lo, hi int) {
	lo, hi = 255, 0
	for y := 0; y < s.H; y++ {
		for x := 0; x < s.W; x++ {
			v := int(s.Pix[y*s.Stride+x*4+1])
			lo, hi = min(lo, v), max(hi, v)
		}
	}
	return lo, hi
}

func TestResampleCheckerboardNoAliasing(t *testing.T) {
	// A one-pixel checkerboard averages to grey at any reduction; a
	// filter that skips source pixels shows black and white instead.
	src := checkerboard(64, 1)
	for _, n := range []int{20, 13, 7} {
		// A box of side f over a checkerboard is off its mean by at
		// most 1/(2f²) of full scale (the unmatched part of each axis
		// is under one pixel).
		f := 64 / float64(n)
		areaTol := int(math.Ceil(255/(2*f*f))) + 1
		for _, tc := range []struct {
			r   Resample
			tol int
		}{{ResampleArea, areaTol}, {ResampleCatmullRom, 16}} {
			lo, hi := spread(Resize(src, n, n, tc.r))
			if lo < 128-tc.tol || hi > 127+tc.tol {
				t.Errorf("filter %d to %d px: values %d..%d, want 127.5±%d", tc.r, n, lo, hi, tc.tol)
			}
		}
		// The test only means something if bilinear does alias here.
		if lo, hi := spread(Resize(src, n, n, ResampleBilinear)); hi-lo < 100 {
			t.Errorf("bilinear to %d px: values %d..%d; expected aliasing", n, lo, hi)
		}
	}
}

func TestResampleRotatedCheckerboard(t *testing.T) {
	src := checkerboard(64, 1)
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		d := NewSurface(40, 40)
		d.Translate(20, 20)
		d.Rotate(math.Pi / 6)
		d.DrawImageResampled(src, Rect{X: -8, Y: -8, W: 16, H: 16}, r)
		// The 16 px square's inside (rotated) covers the centre 10×10.
		for y := 15; y < 25; y++ {
			for x := 15; x < 25; x++ {
				p := d.Pix[y*d.Stride+x*4:]
				if p[3] != 255 || p[1] < 100 || p[1] > 155 {
					t.Fatalf("filter %d (%d,%d) = %v, want opaque grey", r, x, y, p[:4])
				}
			}
		}
	}
}

func TestResampleConstantAndRamp(t *testing.T) {
	// A flat image stays flat, edges included (weights are normalised
	// over the pixels inside), at any scale.
	flat := NewSurface(30, 30)
	flat.Clear(RGBA(200, 100, 50, 255))
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		for _, n := range []int{7, 30, 71} {
			got := Resize(flat, n, n+3, r)
			for i := 0; i < len(got.Pix); i += 4 {
				if got.Pix[i] != 50 || got.Pix[i+1] != 100 || got.Pix[i+2] != 200 || got.Pix[i+3] != 255 {
					t.Fatalf("filter %d size %d pixel %d = %v", r, n, i/4, got.Pix[i:i+4])
				}
			}
		}
	}
	// Catmull-Rom reproduces a linear ramp exactly when enlarging, away
	// from the edges.
	ramp := NewSurface(32, 4)
	for y := 0; y < 4; y++ {
		for x := 0; x < 32; x++ {
			v := uint8(x * 8)
			i := y*ramp.Stride + x*4
			ramp.Pix[i], ramp.Pix[i+1], ramp.Pix[i+2], ramp.Pix[i+3] = v, v, v, 255
		}
	}
	got := Resize(ramp, 128, 4, ResampleCatmullRom)
	for x := 8; x < 120; x++ {
		u := (float64(x)+0.5)/4 - 0.5
		want := u * 8
		if g := float64(got.Pix[x*4+1]); math.Abs(g-want) > 0.51 {
			t.Fatalf("ramp x=%d = %v, want %v", x, g, want)
		}
	}
}

func TestResamplePremultipliedValid(t *testing.T) {
	// Catmull-Rom overshoots next to hard edges; the result must still
	// be valid premultiplied colour.
	src := NewSurface(16, 16)
	src.FillRect(Rect{X: 4, Y: 4, W: 4, H: 8}, RGBA(255, 255, 255, 128))
	src.FillRect(Rect{X: 8, Y: 4, W: 4, H: 8}, RGBA(255, 0, 0, 255))
	for _, n := range []int{5, 16, 41} {
		got := Resize(src, n, n, ResampleCatmullRom)
		for i := 0; i < len(got.Pix); i += 4 {
			a := got.Pix[i+3]
			if got.Pix[i] > a || got.Pix[i+1] > a || got.Pix[i+2] > a {
				t.Fatalf("size %d pixel %d = %v: colour above alpha", n, i/4, got.Pix[i:i+4])
			}
		}
	}
}

func TestDrawImageResampledBilinearIsDrawImage(t *testing.T) {
	src := randomSurface(40, 30, 7, false)
	a, b := NewSurface(25, 25), NewSurface(25, 25)
	dst := Rect{X: 1.3, Y: 2.7, W: 17.2, H: 13.9}
	a.DrawImage(src, dst)
	b.DrawImageResampled(src, dst, ResampleBilinear)
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			t.Fatalf("byte %d differs: %d vs %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

func TestResampleOneToOne(t *testing.T) {
	src := randomSurface(9, 7, 3, false)
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		got := Resize(src, 9, 7, r)
		for i := range src.Pix {
			if got.Pix[i] != src.Pix[i] {
				t.Fatalf("filter %d byte %d = %d, want %d", r, i, got.Pix[i], src.Pix[i])
			}
		}
	}
}

func TestResampleDegenerate(t *testing.T) {
	if s := Resize(nil, 3, 2, ResampleArea); s.W != 3 || s.H != 2 {
		t.Fatalf("Resize(nil) = %dx%d", s.W, s.H)
	}
	if s := Resize(randomSurface(4, 4, 1, true), 0, 5, ResampleCatmullRom); s.W != 0 || s.H != 5 {
		t.Fatalf("Resize to 0 wide = %dx%d", s.W, s.H)
	}
	// A huge shrink (whole image into a fraction of a pixel) and a
	// huge enlargement stay bounded and finite.
	src := randomSurface(64, 64, 2, true)
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		d := NewSurface(4, 4)
		d.DrawImageResampled(src, Rect{X: 1, Y: 1, W: 1e-6, H: 1e-6}, r)
		d.DrawImageResampled(src, Rect{X: -1e9, Y: -1e9, W: 2e9, H: 2e9}, r)
		d.Scale(1e-9, 1e-9)
		d.DrawImageResampled(src, Rect{W: 1e9, H: 1e9}, r)
	}
}

// nearSingular is the device-to-source map of issue #179: each device
// pixel is a long thin sliver whose bounding box covers the whole
// source.
func nearSingular() Affine {
	k, eps := 1000.0, 0.001
	return Affine{A: k, B: k, C: -k, D: -k + eps}
}

// TestResampleTapsBounded checks that a rotated or skewed draw reads at
// most maxTaps2D source pixels per axis for each device pixel, however
// large the bounding box of its footprint (issue #179: before the cap a
// near-singular transform read all 1024×1024 source pixels per device
// pixel, about 5 s for one draw).
func TestResampleTapsBounded(t *testing.T) {
	src := NewSurface(1024, 1024)
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		p := newResamplePainter(src, nearSingular(), r)
		if p.axis {
			t.Fatal("near-singular map taken as axis-aligned")
		}
		dst := NewSurface(4, 4)
		for _, d := range [][2]int{{0, 0}, {1, 1}, {3, 2}} {
			p.span2D(dst, d[0], d[1], []uint8{255})
			if nx, ny := len(p.xw), len(p.yw); nx > maxTaps2D || ny > maxTaps2D {
				t.Errorf("filter %d device (%d,%d): %d×%d taps, want at most %d per axis",
					r, d[0], d[1], nx, ny, maxTaps2D)
			}
		}
	}

	// End to end, the draw of the issue finishes and its pixels are
	// valid premultiplied ones (a smaller source keeps it quick under
	// the race detector).
	src = randomSurface(256, 256, 3, false)
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		inv, ok := nearSingular().Invert()
		if !ok {
			t.Fatal("map not invertible")
		}
		dst := NewSurface(256, 256)
		dst.SetTransform(inv)
		dst.DrawImageResampled(src, Rect{W: 256, H: 256}, r)
		for i := 0; i < len(dst.Pix); i += 4 {
			q := dst.Pix[i : i+4]
			if q[0] > q[3] || q[1] > q[3] || q[2] > q[3] {
				t.Fatalf("filter %d: pixel %d = %v not premultiplied", r, i/4, q)
			}
		}
	}
}

// TestResampleCappedFootprint checks the sampled filter used above the
// cap: a constant image stays exact, and a large rotated shrink of a
// fine pattern still comes out near its mean grey.
func TestResampleCappedFootprint(t *testing.T) {
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		p := newResamplePainter(NewSurface(1, 1), Affine{}, r)
		for _, f := range []float64{65, 100, 333.3, 5000} {
			w, lo, step := p.weights(nil, 600.25, f, 1200, maxTaps2D)
			if len(w) > maxTaps2D || step < 2 || lo < 0 || lo+(len(w)-1)*step >= 1200 {
				t.Fatalf("filter %d f=%g: %d taps from %d step %d", r, f, len(w), lo, step)
			}
			var sum float64
			for _, v := range w {
				sum += float64(v)
			}
			if math.Abs(sum-1) > 1e-4 {
				t.Errorf("filter %d f=%g: weights sum to %g", r, f, sum)
			}
		}
	}

	src := checkerboard(1024, 1)
	for _, r := range []Resample{ResampleArea, ResampleCatmullRom} {
		d := NewSurface(8, 8)
		d.Translate(4, 4)
		d.Rotate(math.Pi / 6)
		d.DrawImageResampled(src, Rect{X: -6, Y: -6, W: 12, H: 12}, r)
		for y := 3; y < 5; y++ {
			for x := 3; x < 5; x++ {
				q := d.Pix[y*d.Stride+x*4:]
				if q[3] != 255 || q[1] < 64 || q[1] > 192 {
					t.Errorf("filter %d (%d,%d) = %v, want opaque mid grey", r, x, y, q[:4])
				}
			}
		}
	}
}

func benchResize(b *testing.B, sw, w int, r Resample) {
	src := randomSurface(sw, sw, 1, false)
	dst := NewSurface(w, w)
	b.SetBytes(int64(sw * sw * 4))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clear(dst.Pix)
		dst.DrawImageResampled(src, Rect{W: float64(w), H: float64(w)}, r)
	}
}

func BenchmarkResample(b *testing.B) {
	for _, c := range []struct {
		name  string
		sw, w int
	}{{"emoji136to20", 136, 20}, {"1024to256", 1024, 256}, {"64to256", 64, 256}} {
		for _, r := range []struct {
			name string
			r    Resample
		}{{"Bilinear", ResampleBilinear}, {"Area", ResampleArea}, {"CatmullRom", ResampleCatmullRom}} {
			b.Run(c.name+"/"+r.name, func(b *testing.B) { benchResize(b, c.sw, c.w, r.r) })
		}
	}
}
