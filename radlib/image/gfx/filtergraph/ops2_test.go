package filtergraph

import (
	"errors"
	"math"
	"math/rand"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

func init() {
	fuzzOps = append(fuzzOps,
		func(r *byteReader) Op { return Morphology{Dilate: r.u8()%2 == 0, RadiusX: r.f(), RadiusY: r.f()} },
		func(r *byteReader) Op {
			return Turbulence{BaseFreqX: r.f() / 32, BaseFreqY: r.f() / 32, Octaves: int(r.u8()%40) - 4, Seed: r.f(), Stitch: r.u8()%2 == 0, Fractal: r.u8()%2 == 0}
		},
		func(r *byteReader) Op {
			return DisplacementMap{Scale: r.f(), XChannel: Channel(r.u8() % 5), YChannel: Channel(r.u8() % 5)}
		},
		func(r *byteReader) Op {
			ox, oy := int(r.u8()%5)-1, int(r.u8()%5)-1
			k := make([]float64, int(r.u8()%20))
			for i := range k {
				k[i] = r.f()
			}
			return ConvolveMatrix{OrderX: ox, OrderY: oy, Kernel: k, Divisor: r.f(), Bias: r.f(), TargetX: int(r.u8()%4) - 1, TargetY: int(r.u8()%4) - 1, Edge: EdgeMode(r.u8() % 4), PreserveAlpha: r.u8()%2 == 0}
		},
		func(r *byteReader) Op {
			return DiffuseLighting{SurfaceScale: r.f(), Diffuse: r.f(), Color: gfx.RGB(r.u8(), r.u8(), r.u8()), Light: fuzzLight(r)}
		},
		func(r *byteReader) Op {
			return SpecularLighting{SurfaceScale: r.f(), Specular: r.f(), Exponent: r.f(), Color: gfx.RGB(r.u8(), r.u8(), r.u8()), Light: fuzzLight(r)}
		},
	)
}

func fuzzLight(r *byteReader) Light {
	switch r.u8() % 4 {
	case 0:
		return DistantLight{Azimuth: r.f() * 8, Elevation: r.f() * 8}
	case 1:
		return PointLight{X: r.f(), Y: r.f(), Z: r.f()}
	case 2:
		return SpotLight{X: r.f(), Y: r.f(), Z: r.f(), AtX: r.f(), AtY: r.f(), AtZ: r.f(), Exponent: r.f(), Cone: r.f()}
	}
	return nil
}

func TestSlideExtreme(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for iter := 0; iter < 200; iter++ {
		n := 1 + rng.Intn(40)
		r := rng.Intn(12)
		in := make([]uint8, n)
		for i := range in {
			in[i] = uint8(rng.Intn(256))
		}
		res := make([]uint8, n)
		dq := make([]int, n)
		for _, mx := range []bool{false, true} {
			slideExtreme(in, res, dq, r, mx)
			for i := range in {
				want := in[i]
				for k := max(0, i-r); k <= min(n-1, i+r); k++ {
					if (mx && in[k] > want) || (!mx && in[k] < want) {
						want = in[k]
					}
				}
				if res[i] != want {
					t.Fatalf("n %d r %d max %v at %d: got %d want %d", n, r, mx, i, res[i], want)
				}
			}
		}
	}
}

func TestMorphology(t *testing.T) {
	src := square(20, 20, gfx.Rect{X: 5, Y: 5, W: 10, H: 10}, gfx.RGB(255, 0, 0))
	g := &Graph{Region: gfx.Rect{W: 20, H: 20}, Nodes: []Node{{Op: Morphology{RadiusX: 2, RadiusY: 1}}}}
	out, _ := run(t, g, src, nil)
	if px(out, 6, 6).A != 0 || px(out, 7, 6).A != 255 || px(out, 7, 5).A != 0 {
		t.Fatalf("erode: %v %v %v", px(out, 6, 6), px(out, 7, 6), px(out, 7, 5))
	}
	g.Nodes[0].Op = Morphology{Dilate: true, RadiusX: 2, RadiusY: 2}
	out, _ = run(t, g, src, nil)
	if px(out, 3, 3).A != 255 || px(out, 2, 3).A != 0 {
		t.Fatalf("dilate: %v %v", px(out, 3, 3), px(out, 2, 3))
	}
	g.Nodes[0].Op = Morphology{RadiusX: -1, RadiusY: 3}
	out, _ = run(t, g, src, nil)
	if px(out, 5, 5).A != 255 {
		t.Fatal("negative radius changed the input")
	}
}

func TestTurbulenceOp(t *testing.T) {
	g := &Graph{Region: gfx.Rect{W: 16, H: 16}, Nodes: []Node{{Op: Turbulence{BaseFreqX: 0.1, BaseFreqY: 0.1, Octaves: 2, Fractal: true}}}}
	out, _ := run(t, g, gfx.NewSurface(16, 16), nil)
	nonzero := 0
	for i := 3; i < len(out.Pix); i += 4 {
		if out.Pix[i] != 0 {
			nonzero++
		}
	}
	if nonzero < 200 {
		t.Fatalf("fractal noise mostly transparent: %d", nonzero)
	}
	g.Nodes[0].Op = Turbulence{BaseFreqX: 0.1, BaseFreqY: 0.1, Octaves: 1 << 30}
	if _, _, err := g.Apply(gfx.NewSurface(16, 16), &Options{MaxWork: 1 << 16}); !errors.Is(err, ErrTooLarge) && err != nil {
		t.Fatal(err)
	}
	g.Nodes[0].Op = Turbulence{BaseFreqX: -0.1, BaseFreqY: 0.1, Octaves: 1}
	out, _ = run(t, g, gfx.NewSurface(16, 16), nil)
	if px(out, 3, 3).A != 0 {
		t.Fatal("negative frequency drew")
	}
}

func TestDisplacementMap(t *testing.T) {
	src := square(10, 10, gfx.Rect{X: 2, Y: 0, W: 1, H: 10}, gfx.RGB(0, 0, 255))
	// A map of R = 255 everywhere moves pixels by -scale/2 in x... the
	// output at x takes the input at x + scale*(1-0.5).
	g := &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(255, 128, 0)}, Result: "map"},
		{Op: DisplacementMap{Scale: 4, XChannel: ChannelR, YChannel: ChannelA}, In: Input{Kind: SourceGraphic}, In2: Input{Kind: Named, Name: "map"}},
	}}
	out, _ := run(t, g, src, nil)
	// x + 4*(1-0.5) = x + 2, so the line at 2 shows at 0; alpha 1 gives
	// y + 2 too.
	if px(out, 0, 3) != gfx.RGB(0, 0, 255) || px(out, 2, 3).A != 0 {
		t.Fatalf("displacement: %v %v", px(out, 0, 3), px(out, 2, 3))
	}
}

func TestConvolveMatrix(t *testing.T) {
	src := square(5, 5, gfx.Rect{X: 2, Y: 2, W: 1, H: 1}, gfx.RGB(255, 255, 255))
	g := &Graph{Region: gfx.Rect{W: 5, H: 5}, Nodes: []Node{{Op: ConvolveMatrix{OrderX: 3, OrderY: 3, Kernel: []float64{0, 0, 0, 0, 0, 1, 0, 0, 0}, TargetX: 1, TargetY: 1}}}}
	out, _ := run(t, g, src, nil)
	// The kernel is flipped: weight at column 2 reads x-1, moving the
	// dot one pixel right.
	if px(out, 3, 2) != gfx.RGB(255, 255, 255) || px(out, 2, 2).A != 0 {
		t.Fatalf("shift kernel: %v %v", px(out, 3, 2), px(out, 2, 2))
	}
	box := ConvolveMatrix{OrderX: 3, OrderY: 3, Kernel: []float64{1, 1, 1, 1, 1, 1, 1, 1, 1}, TargetX: 1, TargetY: 1}
	g.Nodes[0].Op = box
	out, _ = run(t, g, src, nil)
	if c := px(out, 1, 1); !near(c, gfx.RGBA(255, 255, 255, 28), 1) {
		t.Fatalf("box: %v", c)
	}
	box.Kernel = box.Kernel[:8]
	g.Nodes[0].Op = box
	out, _ = run(t, g, src, nil)
	if px(out, 2, 2) != gfx.RGB(255, 255, 255) || px(out, 1, 1).A != 0 {
		t.Fatal("bad kernel did not pass the input through")
	}
	g.Nodes[0].Op = ConvolveMatrix{OrderX: 1, OrderY: 1, Kernel: []float64{1}, Bias: 0.5, PreserveAlpha: true}
	out, _ = run(t, g, src, nil)
	if c := px(out, 2, 2); c != gfx.RGB(255, 255, 255) || px(out, 0, 0).A != 0 {
		t.Fatalf("preserveAlpha with bias: %v %v", c, px(out, 0, 0))
	}
}

func TestLighting(t *testing.T) {
	flat := square(8, 8, gfx.Rect{W: 8, H: 8}, gfx.RGB(0, 0, 0))
	// A flat surface lit from straight above at full strength.
	g := &Graph{Region: gfx.Rect{W: 8, H: 8}, Nodes: []Node{{Op: DiffuseLighting{SurfaceScale: 1, Diffuse: 1, Color: gfx.RGB(255, 128, 0), Light: DistantLight{Elevation: 90}}}}}
	out, _ := run(t, g, flat, nil)
	if c := px(out, 4, 4); !near(c, gfx.RGB(255, 128, 0), 2) {
		t.Fatalf("diffuse from above: %v", c)
	}
	// Grazing light leaves the flat surface black.
	g.Nodes[0].Op = DiffuseLighting{SurfaceScale: 1, Diffuse: 1, Color: gfx.RGB(255, 255, 255), Light: DistantLight{Elevation: 0}}
	out, _ = run(t, g, flat, nil)
	if c := px(out, 4, 4); !near(c, gfx.RGB(0, 0, 0), 1) {
		t.Fatalf("grazing diffuse: %v", c)
	}
	// Specular from above: N.H = 1, alpha is the largest channel.
	g.Nodes[0].Op = SpecularLighting{SurfaceScale: 1, Specular: 1, Exponent: 20, Color: gfx.RGB(200, 100, 0), Light: DistantLight{Elevation: 90}}
	out, _ = run(t, g, flat, nil)
	if c := px(out, 4, 4); !near(c, gfx.RGBA(255, 128, 0, 200), 2) {
		t.Fatalf("specular: %v", c)
	}
	// A spot light whose cone misses the pixel.
	g.Nodes[0].Op = DiffuseLighting{SurfaceScale: 1, Diffuse: 1, Color: gfx.RGB(255, 255, 255), Light: SpotLight{X: 0, Y: 0, Z: 10, AtX: 0, AtY: 0, AtZ: 0, Exponent: 1, Cone: 10}}
	out, _ = run(t, g, flat, nil)
	if px(out, 7, 7) != gfx.RGB(0, 0, 0) || px(out, 0, 0).R < 200 {
		t.Fatalf("spot cone: %v %v", px(out, 7, 7), px(out, 0, 0))
	}
	// Point light: brightest under it.
	g.Nodes[0].Op = DiffuseLighting{SurfaceScale: 1, Diffuse: 1, Color: gfx.RGB(255, 255, 255), Light: PointLight{X: 2, Y: 2, Z: 3}}
	out, _ = run(t, g, flat, nil)
	if !(px(out, 2, 2).R > px(out, 7, 7).R) {
		t.Fatal("point light not brightest below it")
	}
}

func TestS2ReviewFixes(t *testing.T) {
	// Duplicate edges of a convolution extend the input's subregion.
	g := &Graph{Region: gfx.Rect{W: 30, H: 30}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(0, 200, 0)}, Subregion: gfx.Rect{X: 10, Y: 10, W: 10, H: 10}},
		{Op: ConvolveMatrix{OrderX: 3, OrderY: 3, Kernel: []float64{1, 1, 1, 1, 1, 1, 1, 1, 1}, TargetX: 1, TargetY: 1, Edge: EdgeDuplicate}},
	}}
	out, _ := run(t, g, gfx.NewSurface(30, 30), nil)
	if c := px(out, 10, 10); c != gfx.RGB(0, 200, 0) {
		t.Fatalf("convolve duplicate edge: %v", c)
	}
	// Dilation reaches into a node subregion from outside it.
	src := square(20, 20, gfx.Rect{X: 12, Y: 5, W: 1, H: 1}, gfx.RGB(255, 0, 0))
	g = &Graph{Region: gfx.Rect{W: 20, H: 20}, Nodes: []Node{{Op: Morphology{Dilate: true, RadiusX: 5, RadiusY: 1}, Subregion: gfx.Rect{X: 0, Y: 0, W: 10, H: 20}}}}
	out, _ = run(t, g, src, nil)
	if px(out, 8, 5).A != 255 {
		t.Fatalf("dilate from outside the subregion: %v", px(out, 8, 5))
	}
	// Far-out noise stays in range on every platform.
	ts := newTurbState(0)
	for _, x := range []float64{1e6, -1e6, 1e9} {
		v := ts.turbulence(0, x, x, 0.5, 0.5, 24, false, true, [4]float64{0, 0, 1e6, 1e6})
		if !(v >= 0 && v <= 2) {
			t.Fatalf("turbulence at %v: %v", x, v)
		}
	}
}

func TestS2ReviewFixes2(t *testing.T) {
	// Erosion does not eat into the input from its subregion's edges.
	g := &Graph{Region: gfx.Rect{W: 30, H: 30}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(0, 200, 0)}, Subregion: gfx.Rect{X: 10, Y: 10, W: 10, H: 10}},
		{Op: Morphology{RadiusX: 2, RadiusY: 2}},
	}}
	out, _ := run(t, g, gfx.NewSurface(30, 30), nil)
	if px(out, 10, 10).A != 255 {
		t.Fatalf("erode at the subregion edge: %v", px(out, 10, 10))
	}
	// Bias applies even when the input is empty.
	g = &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(1, 1, 1)}, Subregion: gfx.Rect{X: 0, Y: 0, W: 0, H: 5}},
		{Op: ConvolveMatrix{OrderX: 1, OrderY: 1, Kernel: []float64{1}, Bias: 0.5}, Subregion: gfx.Rect{X: 0, Y: 0, W: 10, H: 10}},
	}}
	out, _ = run(t, g, gfx.NewSurface(10, 10), nil)
	if a := px(out, 5, 5).A; a < 127 || a > 129 {
		t.Fatalf("bias over an empty input: %v", px(out, 5, 5))
	}
}

func TestReviewFixesLightPointerAndEmptyName(t *testing.T) {
	flat := square(8, 8, gfx.Rect{W: 8, H: 8}, gfx.RGB(0, 0, 0))
	g := &Graph{Region: gfx.Rect{W: 8, H: 8}, Nodes: []Node{{Op: DiffuseLighting{SurfaceScale: 1, Diffuse: 1, Color: gfx.RGB(255, 128, 0), Light: PointLight{X: 4, Y: 4, Z: 100}}, Subregion: unset}}}
	want, _ := run(t, g, flat, nil)
	for _, lt := range []Light{&PointLight{X: 4, Y: 4, Z: 100}, &DistantLight{Elevation: 90}, &SpotLight{X: 4, Y: 4, Z: 100, AtX: 4, AtY: 4, Cone: 90}} {
		g.Nodes[0].Op = DiffuseLighting{SurfaceScale: 1, Diffuse: 1, Color: gfx.RGB(255, 128, 0), Light: lt}
		out, _ := run(t, g, flat, nil)
		if c := px(out, 4, 4); !near(c, px(want, 4, 4), 2) {
			t.Errorf("%T: %v, want %v", lt, c, px(want, 4, 4))
		}
	}
	// A nil pointer light lights nothing and does not panic.
	g.Nodes[0].Op = SpecularLighting{SurfaceScale: 1, Specular: 1, Exponent: 1, Color: gfx.RGB(255, 255, 255), Light: (*PointLight)(nil)}
	run(t, g, flat, nil)

	// A Named input with an empty name reads the previous result, even
	// when an earlier node has an empty Result.
	g = &Graph{Region: gfx.Rect{W: 4, H: 4}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(255, 0, 0)}, Subregion: unset},
		{Op: Flood{Color: gfx.RGB(0, 255, 0)}, Result: "x", Subregion: unset},
		{Op: Offset{}, In: Input{Kind: Named}, Subregion: unset},
	}}
	out, _ := run(t, g, flat, nil)
	if c := px(out, 1, 1); !near(c, gfx.RGB(0, 255, 0), 1) {
		t.Errorf("empty name: %v", c)
	}
}

func TestLatticeIndex(t *testing.T) {
	slow := func(t float64) (int, float64) {
		ti := math.Trunc(t)
		return int(int64(math.Mod(ti, 65536))) & turbBM, t - ti
	}
	for _, v := range []float64{0, 0.5, -0.5, 1, -1, 255.9, -255.9, 256, -257.25, 65535.5, -65537, 1<<31 - 1, -(1 << 31), 1 << 31, 3e9, -3e9, 1e15, -1e15} {
		i, f := latticeIndex(v)
		wi, wf := slow(v)
		if i != wi || f != wf {
			t.Errorf("latticeIndex(%v) = %d, %v; want %d, %v", v, i, f, wi, wf)
		}
	}
}
