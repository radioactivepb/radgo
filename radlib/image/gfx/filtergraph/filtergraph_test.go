package filtergraph

import (
	"errors"
	"image"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

var nan = math.NaN()

// sub is an unset subregion.
var unset = gfx.Rect{X: nan, Y: nan, W: nan, H: nan}

func node(op Op) Node { return Node{Op: op, Subregion: unset} }

// square returns a w×h surface with an opaque colour square at r.
func square(w, h int, r gfx.Rect, c gfx.Color) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	s.FillRect(r, c)
	return s
}

func run(t *testing.T, g *Graph, src *gfx.Surface, o *Options) (*gfx.Surface, image.Point) {
	t.Helper()
	out, at, err := g.Apply(src, o)
	if err != nil {
		t.Fatal(err)
	}
	return out, at
}

func px(s *gfx.Surface, x, y int) gfx.Color { return s.Pixel(x, y) }

func near(a, b gfx.Color, tol int) bool {
	d := func(x, y uint8) int { return int(math.Abs(float64(int(x) - int(y)))) }
	return d(a.R, b.R) <= tol && d(a.G, b.G) <= tol && d(a.B, b.B) <= tol && d(a.A, b.A) <= tol
}

func TestRegionAndOffset(t *testing.T) {
	src := square(20, 20, gfx.Rect{X: 2, Y: 2, W: 4, H: 4}, gfx.RGB(255, 0, 0))
	g := &Graph{Region: gfx.Rect{X: 1, Y: 1, W: 10, H: 10}, Nodes: []Node{node(Offset{DX: 3, DY: 1})}}
	out, at := run(t, g, src, nil)
	if at != image.Pt(1, 1) || out.W != 10 || out.H != 10 {
		t.Fatalf("at %v size %dx%d", at, out.W, out.H)
	}
	// Source pixel (2,2) lands at (5,3), region-local (4,2).
	if c := px(out, 4, 2); c != gfx.RGB(255, 0, 0) {
		t.Fatalf("shifted pixel %v", c)
	}
	if c := px(out, 3, 2); c.A != 0 {
		t.Fatalf("left of shifted square %v", c)
	}
	// With a scale of 2, offsets and the region double.
	src2 := square(40, 40, gfx.Rect{X: 4, Y: 4, W: 8, H: 8}, gfx.RGB(255, 0, 0))
	out, at = run(t, g, src2, &Options{Transform: gfx.Scale(2, 2)})
	if at != image.Pt(2, 2) || out.W != 20 {
		t.Fatalf("scaled: at %v w %d", at, out.W)
	}
	if c := px(out, 4-2+6, 4-2+2); c.A != 255 {
		t.Fatalf("scaled shift %v", c)
	}
}

func TestFloodSubregion(t *testing.T) {
	g := &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{{Op: Flood{Color: gfx.RGBA(0, 0, 255, 128)}, Subregion: gfx.Rect{X: 2, Y: nan, W: 3, H: nan}}}}
	out, _ := run(t, g, gfx.NewSurface(10, 10), nil)
	if c := px(out, 2, 9); !near(c, gfx.RGBA(0, 0, 255, 128), 1) {
		t.Fatalf("inside %v", c)
	}
	if c := px(out, 5, 0); c.A != 0 {
		t.Fatalf("outside %v", c)
	}
	if c := px(out, 1, 0); c.A != 0 {
		t.Fatalf("outside %v", c)
	}
}

func TestComposite(t *testing.T) {
	half := gfx.RGBA(255, 0, 0, 128)
	blue := gfx.RGB(0, 0, 255)
	cases := []struct {
		op   Composite
		want gfx.Color
	}{
		{Composite{Operator: CompositeOver}, gfx.RGB(128, 0, 127)},
		{Composite{Operator: CompositeIn}, half},
		{Composite{Operator: CompositeOut}, gfx.Color{}},
		{Composite{Operator: CompositeAtop}, gfx.RGB(128, 0, 127)},
		{Composite{Operator: CompositeXor}, gfx.RGBA(0, 0, 255, 127)},
		{Composite{Operator: CompositeLighter}, gfx.RGB(128, 0, 255)},
		{Composite{Operator: CompositeArithmetic, K2: 1, K3: 1}, gfx.RGB(128, 0, 255)},
		{Composite{Operator: CompositeArithmetic, K4: 0.5}, gfx.RGBA(255, 255, 255, 128)},
	}
	for _, tc := range cases {
		g := &Graph{Region: gfx.Rect{W: 1, H: 1}, Nodes: []Node{
			{Op: Flood{Color: blue}, Result: "b", Subregion: unset},
			{Op: Flood{Color: half}, Result: "a", Subregion: unset},
			{Op: tc.op, In: Input{Kind: Named, Name: "a"}, In2: Input{Kind: Named, Name: "b"}, Subregion: unset},
		}}
		out, _ := run(t, g, gfx.NewSurface(1, 1), nil)
		if c := px(out, 0, 0); !near(c, tc.want, 2) {
			t.Errorf("%+v: got %v want %v", tc.op, c, tc.want)
		}
	}
}

func TestMergeBlendNamed(t *testing.T) {
	src := square(4, 4, gfx.Rect{W: 4, H: 4}, gfx.RGB(200, 100, 50))
	g := &Graph{Region: gfx.Rect{W: 4, H: 4}, Nodes: []Node{
		node(Flood{Color: gfx.RGB(0, 0, 255)}),
		{Op: Blend{Mode: gfx.Multiply}, In: Input{Kind: SourceGraphic}, In2: Input{Kind: Named, Name: "missing"}, Subregion: unset},
	}}
	out, _ := run(t, g, src, nil)
	// An unknown name means the previous result: the flood.
	if c := px(out, 1, 1); !near(c, gfx.RGB(0, 0, 50), 1) {
		t.Fatalf("multiply %v", c)
	}
	g.Nodes = []Node{
		{Op: Flood{Color: gfx.RGB(0, 255, 0)}, Subregion: gfx.Rect{X: 0, Y: 0, W: 2, H: 4}},
		{Op: Merge{Inputs: []Input{{Kind: SourceGraphic}, {}}}, Subregion: unset},
	}
	out, _ = run(t, g, src, nil)
	if px(out, 0, 0) != gfx.RGB(0, 255, 0) || px(out, 3, 0) != gfx.RGB(200, 100, 50) {
		t.Fatalf("merge %v %v", px(out, 0, 0), px(out, 3, 0))
	}
}

func TestColorMatrixAndTransfer(t *testing.T) {
	src := square(1, 1, gfx.Rect{W: 1, H: 1}, gfx.RGB(255, 0, 0))
	one := func(n Node) gfx.Color {
		out, _ := run(t, &Graph{Region: gfx.Rect{W: 1, H: 1}, Nodes: []Node{n}}, src, nil)
		return px(out, 0, 0)
	}
	if c := one(node(Saturate(0))); !near(c, gfx.RGB(54, 54, 54), 1) {
		t.Errorf("saturate 0: %v", c)
	}
	if c := one(node(LuminanceToAlpha())); !near(c, gfx.RGBA(0, 0, 0, 54), 1) {
		t.Errorf("luminanceToAlpha: %v", c)
	}
	if c := one(node(HueRotate(0))); !near(c, gfx.RGB(255, 0, 0), 1) {
		t.Errorf("hueRotate 0: %v", c)
	}
	ct := ComponentTransfer{
		R: Transfer{Type: Linear, Slope: 0.5, Intercept: 0.1},
		G: Transfer{Type: Table, Table: []float64{0.2, 1}},
		B: Transfer{Type: Discrete, Table: []float64{0.4, 1}},
		A: Transfer{Type: Gamma, Amplitude: 1, Exponent: 1, Offset: -0.5},
	}
	if c := one(node(ct)); !near(c, gfx.RGBA(153, 51, 102, 128), 1) {
		t.Errorf("transfer: %v", c)
	}
}

func TestLinearRGB(t *testing.T) {
	// A flood in linear light comes back as the same sRGB colour.
	g := &Graph{Region: gfx.Rect{W: 2, H: 2}, Nodes: []Node{{Op: Flood{Color: gfx.RGB(128, 64, 200)}, Subregion: unset, LinearRGB: true}}}
	out, _ := run(t, g, gfx.NewSurface(2, 2), nil)
	if c := px(out, 0, 0); !near(c, gfx.RGB(128, 64, 200), 3) {
		t.Fatalf("round trip %v", c)
	}
	// Blending 50% white over black in linear light gives a lighter
	// grey than in sRGB.
	src := square(1, 1, gfx.Rect{W: 1, H: 1}, gfx.RGB(0, 0, 0))
	mk := func(lin bool) gfx.Color {
		g := &Graph{Region: gfx.Rect{W: 1, H: 1}, Nodes: []Node{
			{Op: Flood{Color: gfx.RGBA(255, 255, 255, 128)}, Subregion: unset, LinearRGB: lin},
			{Op: Composite{}, In2: Input{Kind: SourceGraphic}, Subregion: unset, LinearRGB: lin},
		}}
		out, _ := run(t, g, src, nil)
		return px(out, 0, 0)
	}
	if s, l := mk(false), mk(true); !(l.R > s.R+40) {
		t.Fatalf("linear %v not lighter than srgb %v", l, s)
	}
}

func TestBlur(t *testing.T) {
	src := square(41, 41, gfx.Rect{X: 20, Y: 20, W: 1, H: 1}, gfx.RGB(255, 255, 255))
	g := &Graph{Region: gfx.Rect{W: 41, H: 41}, Nodes: []Node{node(GaussianBlur{StdDevX: 3, StdDevY: 3})}}
	out, _ := run(t, g, src, nil)
	c, l, r, u := px(out, 20, 20), px(out, 17, 20), px(out, 23, 20), px(out, 20, 17)
	if c.A == 255 || c.A == 0 || l != r || l != u {
		t.Fatalf("blur not symmetric: centre %v left %v right %v up %v", c, l, r, u)
	}
	// X only.
	g.Nodes[0].Op = GaussianBlur{StdDevX: 3}
	out, _ = run(t, g, src, nil)
	if px(out, 20, 19).A != 0 || px(out, 18, 20).A == 0 {
		t.Fatalf("x-only blur spread wrongly")
	}
	// Zero and negative pass the input through.
	for _, op := range []GaussianBlur{{}, {StdDevX: -1, StdDevY: 2}} {
		g.Nodes[0].Op = op
		out, _ = run(t, g, src, nil)
		if px(out, 20, 20) != gfx.RGB(255, 255, 255) {
			t.Fatalf("%+v changed the input", op)
		}
	}
	// Duplicate edges keep an opaque fill opaque at its border.
	full := square(10, 10, gfx.Rect{W: 10, H: 10}, gfx.RGB(0, 255, 0))
	g = &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{node(GaussianBlur{StdDevX: 3, StdDevY: 3, Edge: EdgeDuplicate})}}
	out, _ = run(t, g, full, nil)
	if c := px(out, 0, 0); c != gfx.RGB(0, 255, 0) {
		t.Fatalf("duplicate edge corner %v", c)
	}
	g.Nodes[0].Op = GaussianBlur{StdDevX: 3, StdDevY: 3}
	out, _ = run(t, g, full, nil)
	if c := px(out, 0, 0); c.A > 200 {
		t.Fatalf("none edge corner %v", c)
	}
}

func TestDropShadowImageTile(t *testing.T) {
	src := square(20, 20, gfx.Rect{X: 5, Y: 5, W: 4, H: 4}, gfx.RGB(255, 0, 0))
	g := &Graph{Region: gfx.Rect{W: 20, H: 20}, Nodes: []Node{node(DropShadow{DX: 6, DY: 0, Color: gfx.RGB(0, 0, 255)})}}
	out, _ := run(t, g, src, nil)
	if px(out, 6, 6) != gfx.RGB(255, 0, 0) || px(out, 12, 6) != gfx.RGB(0, 0, 255) || px(out, 16, 6).A != 0 {
		t.Fatalf("drop shadow %v %v %v", px(out, 6, 6), px(out, 12, 6), px(out, 16, 6))
	}
	img := Image{Draw: func(cv gfx.Canvas) { cv.FillRect(gfx.Rect{X: 1, Y: 1, W: 1, H: 1}, gfx.RGB(0, 255, 0)) }}
	g = &Graph{Region: gfx.Rect{W: 8, H: 8}, Nodes: []Node{
		{Op: img, Subregion: gfx.Rect{X: 0, Y: 0, W: 2, H: 2}},
		{Op: Tile{}, Subregion: gfx.Rect{W: 8, H: 8}},
	}}
	out, _ = run(t, g, gfx.NewSurface(8, 8), nil)
	for _, p := range []image.Point{{1, 1}, {3, 3}, {5, 1}, {7, 7}} {
		if px(out, p.X, p.Y) != gfx.RGB(0, 255, 0) {
			t.Errorf("tile at %v: %v", p, px(out, p.X, p.Y))
		}
	}
	if px(out, 2, 2).A != 0 {
		t.Errorf("tile gap filled")
	}
}

func TestSubregionDefaultsToUnion(t *testing.T) {
	g := &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(255, 0, 0)}, Subregion: gfx.Rect{X: 2, Y: 2, W: 2, H: 2}},
		node(GaussianBlur{StdDevX: 2, StdDevY: 2}),
	}}
	out, _ := run(t, g, gfx.NewSurface(10, 10), nil)
	if px(out, 1, 3).A != 0 || px(out, 3, 3).A == 0 {
		t.Fatalf("blur escaped its input's subregion: %v", px(out, 1, 3))
	}
}

func TestLimits(t *testing.T) {
	src := gfx.NewSurface(10, 10)
	blur := node(GaussianBlur{StdDevX: 1, StdDevY: 1})
	cases := []struct {
		name string
		g    *Graph
		o    *Options
		want error
	}{
		{"pixels", &Graph{Region: gfx.Rect{W: 1000, H: 1000}, Nodes: []Node{blur}}, &Options{MaxPixels: 1000}, ErrTooLarge},
		{"huge region", &Graph{Region: gfx.Rect{W: 1e12, H: 1e12}, Nodes: []Node{blur}}, nil, ErrInvalid},
		{"nodes", &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{blur, blur, blur}}, &Options{MaxNodes: 2}, ErrTooLarge},
		{"work", &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{blur, blur, blur}}, &Options{MaxWork: 3000}, ErrTooLarge},
		{"live", &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{
			{Op: Flood{}, Result: "a", Subregion: unset}, {Op: Flood{}, Result: "b", Subregion: unset},
			{Op: Merge{Inputs: []Input{{Kind: Named, Name: "a"}, {Kind: Named, Name: "b"}}}, Subregion: unset},
		}}, &Options{MaxLive: 250}, ErrTooLarge},
		{"rotation", &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{blur}}, &Options{Transform: gfx.Rotate(1)}, ErrInvalid},
		{"no op", &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{{}}}, nil, ErrInvalid},
		{"no nodes", &Graph{Region: gfx.Rect{W: 10, H: 10}}, nil, ErrInvalid},
		{"nan region", &Graph{Region: gfx.Rect{X: nan, W: 10, H: 10}, Nodes: []Node{blur}}, nil, ErrInvalid},
	}
	for _, tc := range cases {
		_, _, err := tc.g.Apply(src, tc.o)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	// An empty region is not an error.
	out, _, err := (&Graph{Region: gfx.Rect{W: 0, H: 10}, Nodes: []Node{blur}}).Apply(src, nil)
	if out != nil || err != nil {
		t.Fatalf("empty region: %v %v", out, err)
	}
	// A huge blur is capped, not refused.
	big := &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{node(GaussianBlur{StdDevX: 1e12, StdDevY: 1e12})}}
	if _, _, err := big.Apply(src, nil); err != nil {
		t.Fatal(err)
	}
}

func TestReviewFixes(t *testing.T) {
	src := gfx.NewSurface(10, 10)
	// Unread results are freed: five floods fit in two live buffers.
	g := &Graph{Region: gfx.Rect{W: 10, H: 10}}
	for i := 0; i < 5; i++ {
		g.Nodes = append(g.Nodes, Node{Op: Flood{Color: gfx.RGB(1, 2, 3)}, Result: "x"})
	}
	if _, _, err := g.Apply(src, &Options{MaxLive: 200}); err != nil {
		t.Fatalf("unread results kept alive: %v", err)
	}
	// Many transparent inputs share one buffer, and a huge input list
	// is refused before anything is allocated.
	ins := make([]Input, 200)
	for i := range ins {
		ins[i] = Input{Kind: Transparent}
	}
	g = &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{{Op: Merge{Inputs: ins}}}}
	if _, _, err := g.Apply(src, &Options{MaxLive: 300}); err != nil {
		t.Fatalf("transparent inputs: %v", err)
	}
	g.Nodes[0].Op = Merge{Inputs: make([]Input, 100000)}
	if _, _, err := g.Apply(src, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("100000 inputs: %v", err)
	}
	// A region too wide for a 32-bit int is invalid.
	g = &Graph{Region: gfx.Rect{X: -1 << 30, W: 1 << 31, H: 1}, Nodes: []Node{{Op: Flood{}}}}
	if _, _, err := g.Apply(src, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("2^31 wide region: %v", err)
	}
	// Tile fills the region by default.
	g = &Graph{Region: gfx.Rect{W: 8, H: 8}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(0, 255, 0)}, Subregion: gfx.Rect{X: 0, Y: 0, W: 1, H: 1}},
		{Op: Tile{}},
	}}
	out, _ := run(t, g, gfx.NewSurface(8, 8), nil)
	if px(out, 7, 7) != gfx.RGB(0, 255, 0) {
		t.Fatalf("tile default subregion: %v", px(out, 7, 7))
	}
	// Edge-mode blurs charge their grown area.
	g = &Graph{Region: gfx.Rect{W: 1, H: 1}, Nodes: []Node{{Op: GaussianBlur{StdDevX: 256, StdDevY: 256, Edge: EdgeWrap}}}}
	if _, _, err := g.Apply(gfx.NewSurface(1, 1), &Options{MaxWork: 1 << 20}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("wrap blur of a 1px region: %v", err)
	}
}

func TestReviewFixes2(t *testing.T) {
	// A pointer Tile also fills the region.
	g := &Graph{Region: gfx.Rect{W: 8, H: 8}, Nodes: []Node{
		{Op: Flood{Color: gfx.RGB(0, 255, 0)}, Subregion: gfx.Rect{X: 0, Y: 0, W: 1, H: 1}},
		{Op: &Tile{}},
	}}
	out, _ := run(t, g, gfx.NewSurface(8, 8), nil)
	if px(out, 7, 7) != gfx.RGB(0, 255, 0) {
		t.Fatalf("*Tile default subregion: %v", px(out, 7, 7))
	}
	// A huge subregion is clamped, not emptied.
	g = &Graph{Region: gfx.Rect{W: 4, H: 4}, Nodes: []Node{{Op: Flood{Color: gfx.RGB(1, 2, 3)}, Subregion: gfx.Rect{X: -6e8, Y: -6e8, W: 1.2e9, H: 1.2e9}}}}
	out, _ = run(t, g, gfx.NewSurface(4, 4), nil)
	if px(out, 2, 2) != gfx.RGB(1, 2, 3) {
		t.Fatalf("huge subregion: %v", px(out, 2, 2))
	}
	// A plain blur needs its output and its padded scratch copy beyond
	// the source: 10x10 grown by the reach of 6 each side.
	g = &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{{Op: GaussianBlur{StdDevX: 2, StdDevY: 2}}}}
	if _, _, err := g.Apply(gfx.NewSurface(10, 10), &Options{MaxLive: 200 + 22*22}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := g.Apply(gfx.NewSurface(10, 10), &Options{MaxLive: 199 + 22*22}); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

func TestSharedCounters(t *testing.T) {
	// A nested Apply, run from an Image op, shares the work and live
	// counters and their limits with the outer one.
	var work, live int64
	inner := &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{{Op: Flood{Color: gfx.RGB(1, 2, 3)}}}}
	var innerErr error
	outer := &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{{Op: Image{Draw: func(cv gfx.Canvas) {
		_, _, innerErr = inner.Apply(gfx.NewSurface(10, 10), &Options{MaxWork: 3000, Work: &work, Live: &live})
	}}}}}
	if _, _, err := outer.Apply(gfx.NewSurface(10, 10), &Options{MaxWork: 3000, Work: &work, Live: &live}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(innerErr, ErrTooLarge) {
		t.Fatalf("inner Apply did not see the outer's work: %v (work %d)", innerErr, work)
	}
	if live != 0 {
		t.Fatalf("live pixels left counted: %d", live)
	}
}

func TestSharedCountersAlone(t *testing.T) {
	// The inner graph alone fits the limit used above.
	inner := &Graph{Region: gfx.Rect{W: 10, H: 10}, Nodes: []Node{{Op: Flood{Color: gfx.RGB(1, 2, 3)}}}}
	if _, _, err := inner.Apply(gfx.NewSurface(10, 10), &Options{MaxWork: 3000}); err != nil {
		t.Fatal(err)
	}
}
