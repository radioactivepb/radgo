package filtergraph

import (
	"image"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// gaussBox is the value at x of a Gaussian blur of a bar from a to b,
// from 0 to 1.
func gaussBox(x, a, b, s float64) float64 {
	return (math.Erf((b-x)/(s*math.Sqrt2)) - math.Erf((a-x)/(s*math.Sqrt2))) / 2
}

func TestLargeBlur(t *testing.T) {
	const w = 1400
	src := gfx.NewSurface(w, 40)
	src.FillRect(gfx.Rect{X: 500, W: 400, H: 40}, gfx.RGB(255, 0, 0))
	blurred := func(s float64, edge EdgeMode) *gfx.Surface {
		out, _ := run(t, &Graph{Region: gfx.Rect{W: w, H: 40}, Nodes: []Node{{Op: GaussianBlur{StdDevX: s, Edge: edge}}}}, src, nil)
		return out
	}
	// On both sides of where blurs switch to a shrunk copy, and past
	// gfx.MaxBlurSigma, the result is the Gaussian.
	for _, s := range []float64{30, 48, 49, 100, 200, 257, 450, 900} {
		out := blurred(s, EdgeNone)
		for _, x := range []int{0, 1, 300, 499, 500, 700, 899, 1200, w - 1} {
			want := 255 * gaussBox(float64(x)+0.5, 500, 900, s)
			if got := float64(px(out, x, 20).A); math.Abs(got-want) > 5 {
				t.Errorf("sigma %v: alpha %v at %d, want %.1f", s, got, x, want)
			}
		}
	}
	// A blur far larger than the region leaves nothing, and with an edge
	// mode the average (wrap) or the edge colour (duplicate).
	for _, s := range []float64{1e6, 1e12} {
		if a := px(blurred(s, EdgeNone), 700, 20).A; a != 0 {
			t.Errorf("sigma %v: alpha %d, want 0", s, a)
		}
		if a := px(blurred(s, EdgeWrap), 3, 20).A; math.Abs(float64(a)-255*400.0/w) > 3 {
			t.Errorf("wrapped sigma %v: alpha %d, want %d", s, a, 255*400/w)
		}
	}
	// A solid input stays solid with duplicated edges.
	src.FillRect(gfx.Rect{W: w, H: 40}, gfx.RGB(255, 0, 0))
	for _, x := range []int{0, 700, w - 1} {
		if c := px(blurred(400, EdgeDuplicate), x, 0); c != gfx.RGB(255, 0, 0) {
			t.Errorf("solid with duplicated edges: %v at %d", c, x)
		}
	}
}

func TestShrink(t *testing.T) {
	// The mean colour is kept when cells split pixels, on a part of a
	// buffer.
	const w = 9
	pix := make([]byte, w*7*4)
	for i := range pix {
		pix[i] = 200
	}
	dst := make([]byte, 3*2*4)
	r := image.Rect(1, 1, 8, 6)
	shrink(dst, 3, 2, pix, w, r)
	for i, v := range dst {
		if v != 200 {
			t.Fatalf("byte %d is %d, want 200", i, v)
		}
	}
	clear(pix)
	pix[(1*w+3)*4+3] = 210 // the third column of 7: 1/3 in cell 0, 2/3 in cell 1
	shrink(dst, 3, 2, pix, w, r)
	cell := 7.0 / 3 * 5 / 2
	if a, b := float64(dst[3]), float64(dst[7]); math.Abs(a-210/cell/3) > 0.6 || math.Abs(b-210/cell*2/3) > 0.6 {
		t.Errorf("split pixel: %v and %v", a, b)
	}
}

func TestReach(t *testing.T) {
	in := func(name string) Input { return Input{Kind: Named, Name: name} }
	sg := Input{Kind: SourceGraphic}
	for _, tc := range []struct {
		name  string
		nodes []Node
		x, y  float64
	}{
		{"empty", nil, 0, 0},
		{"colour", []Node{{Op: Saturate(0)}}, 0, 0},
		{"blur", []Node{{Op: GaussianBlur{StdDevX: 10}}}, 61, 0},
		{"offset", []Node{{Op: Offset{DX: -5, DY: 7}}}, 11, 22},
		{"pointer", []Node{{Op: &Offset{DX: -5, DY: 7}}}, 11, 22},
		{"NaN", []Node{{Op: Offset{DX: math.NaN(), DY: 7}}}, 0, 22},
		{"shadow", []Node{{Op: DropShadow{DX: 5, StdDevX: 10, StdDevY: 10}}}, 72, 92},
		{"chain", []Node{{Op: Offset{DX: 5}}, {Op: Offset{DX: 5}}}, 22, 2},
		{"longest branch", []Node{{Op: Offset{DX: 5}, Result: "a"}, {Op: Offset{DX: 50}, In: sg}, {Op: Merge{Inputs: []Input{in("a"), {}}}}}, 101, 1},
		{"unused branch", []Node{{Op: Offset{DX: 50}}, {Op: Offset{DX: 5}, In: sg}}, 11, 1},
		{"wrap", []Node{{Op: ConvolveMatrix{OrderX: 1, OrderY: 1, Kernel: []float64{1}, Edge: EdgeWrap}}}, math.Inf(1), math.Inf(1)},
		{"tile", []Node{{Op: Tile{}}}, math.Inf(1), math.Inf(1)},
	} {
		x, y := (&Graph{Nodes: tc.nodes}).Reach(gfx.Scale(2, -3))
		if x != tc.x || y != tc.y {
			t.Errorf("%s: reach %v, %v, want %v, %v", tc.name, x, y, tc.x, tc.y)
		}
	}
}

func TestWorkCountsBuffersAndConversions(t *testing.T) {
	// Cheap primitives charge for the buffers they fill, and a change of
	// colour space between nodes for its copy.
	work := func(linear bool) (w int64) {
		g := &Graph{Region: gfx.Rect{W: 100, H: 100}}
		for i := 0; i < 100; i++ {
			g.Nodes = append(g.Nodes, Node{Op: Offset{}, LinearRGB: linear && i%2 == 0})
		}
		if _, _, err := g.Apply(gfx.NewSurface(100, 100), &Options{Work: &w}); err != nil {
			t.Fatal(err)
		}
		return w
	}
	const px = 100 * 100 * 100
	if w := work(false); w < px*(1+costBuffer) {
		t.Errorf("offsets: %d units for %d pixels", w, px)
	}
	if w := work(true); w < px*(1+2*costBuffer+costCopy+costConvert) {
		t.Errorf("offsets alternating colour spaces: %d units for %d pixels", w, px)
	}
}

func TestFreedBuffersStayInsideMaxLive(t *testing.T) {
	// Freed buffers kept for reuse are let go when a scratch buffer
	// needs the room, and before an Image draws.
	c := &evalCtx{w: 10, h: 10, opts: Options{MaxLive: 300, MaxWork: 1 << 20}}
	c.work, c.live = &c.own, &c.ownLive
	a, _ := c.alloc(false)
	b, _ := c.alloc(false)
	c.free(a)
	c.free(b)
	done, err := c.scratch(100)
	if err != nil || len(c.pool) != 2 {
		t.Fatalf("scratch that fits: %v, %d buffers kept", err, len(c.pool))
	}
	done()
	if _, err := c.scratch(200); err != nil || len(c.pool) != 0 {
		t.Fatalf("scratch that does not: %v, %d buffers kept", err, len(c.pool))
	}
}
