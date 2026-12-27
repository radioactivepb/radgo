package outlinetext

import (
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// junkPolys returns n random filled polygons of 3 to 9 corners, 2 to 8
// units across, scattered over an A3-sized page: hatch dots, arrowheads
// and pieces of symbols rather than text.
func junkPolys(seed int64, n int) []Poly { return junkPolysOn(seed, n, 1150, 800) }

// junkPolysOn is junkPolys on a w by h page.
func junkPolysOn(seed int64, n int, w, h float64) []Poly {
	rnd := rand.New(rand.NewSource(seed))
	var polys []Poly
	for i := 0; i < n; i++ {
		x, y, s := rnd.Float64()*w+20, rnd.Float64()*h+20, 2+rnd.Float64()*6
		k := 3 + rnd.Intn(7)
		var q []drawing.Point
		for j := 0; j < k; j++ {
			a := 2*math.Pi*float64(j)/float64(k) + (rnd.Float64()-0.5)*0.6
			r := s * (0.4 + 0.6*rnd.Float64())
			q = append(q, drawing.Point{X: x + r*math.Cos(a), Y: y + r*math.Sin(a)})
		}
		polys = append(polys, Poly{Rings: [][]drawing.Point{q}, Key: "k", Tag: i})
	}
	return polys
}

// allRuns reads polys without a look at the typeface as a whole, which
// would take most junk away by itself.
func allRuns(rz *Recognizer, polys []Poly) []Run {
	r := &rec{polys: polys, opt: rz.opt, faces: rz.faces, own: rz.own}
	r.makeBlobs()
	return r.run()
}

var junkOpts = Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 1, TouchEps: 0.03}

// TestJunkDense reads 400 junk polygons at the density of 2,000 on A3
// (a page a fifth the area). It is cheap enough for every run, including
// -race and -short, and its crowded lines have overlapping blobs that
// recognizeLine must merge into one character, which TestJunkShapes's
// smaller -race page does not reach (#143).
func TestJunkDense(t *testing.T) {
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	k := math.Sqrt(5)
	runs := allRuns(rz, junkPolysOn(1, 400, 1150/k, 800/k))
	t.Logf("400 dense junk polygons: %d runs", len(runs))
	if len(runs) > 30 {
		t.Errorf("400 dense junk polygons read as %d runs, want at most 30", len(runs))
	}
}

// Random filled polygons are mostly not read as text. Measured over seeds
// 1-3 (6,000 polygons): 3,342 runs without the hole and shape checks, 341
// with them; what remains is mostly "v" for triangles, which an
// arrowhead does resemble.
func TestJunkShapes(t *testing.T) {
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	n := 2000
	if testutil.RaceEnabled {
		// The checks-off pass below took over 100 s under -race at
		// 2,000 polygons (#143). At 400 (seed 1): 18 runs on, 334 off.
		n = 400
	}
	runs := allRuns(rz, junkPolys(1, n))
	t.Logf("%d junk polygons: %d runs", n, len(runs))
	if limit := 150 * n / 2000; len(runs) > limit {
		t.Errorf("%d junk polygons read as %d runs, want at most %d", n, len(runs), limit)
	}
	if testing.Short() {
		return
	}
	// with the checks off, the same page reads as far more text (slow:
	// about 15 s, since every template is scored)
	off := junkOpts
	off.ShapeTol, off.MaxPairSolidity, off.NoHoleMatch = -1, 1, true
	rz0, _ := New(&off)
	runs0 := allRuns(rz0, junkPolys(1, n))
	t.Logf("checks off: %d runs", len(runs0))
	if len(runs0) <= 3*len(runs) {
		t.Errorf("checks off %d runs, on %d: expected the checks to remove most", len(runs0), len(runs))
	}
}

// Short labels of a wiring diagram still read, upright and vertical, in
// the template font and in FreeSans (regular and bold) when installed.
func TestShortLabels(t *testing.T) {
	labels := []string{"A", "B", "K", "M", "X", "P", "1", "2", "3", "7", "0",
		"L1", "L2", "T1", "M1", "S3", "CR4", "24V", "#14", "5A", "12"}
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	faces := []*face{rz.faces[0], rz.faces[1]}
	for _, p := range []string{"freefont/FreeSans.ttf", "freefont/FreeSansBold.ttf"} {
		data, err := os.ReadFile("/usr/share/fonts/truetype/" + p)
		if err != nil {
			t.Log("not installed:", p)
			continue
		}
		f, err := loadFace(p, data, false)
		if err != nil {
			t.Fatal(err)
		}
		faces = append(faces, f)
	}
	for _, f := range faces {
		for _, s := range labels {
			for _, a := range []float64{0, math.Pi / 2} {
				polys := layout(f, s, 5, a, drawing.Point{X: 100, Y: 50}, "k")
				for k := range polys {
					polys[k].Tag = k
				}
				runs, err := rz.Recognize(polys)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, r := range runs {
					got = append(got, r.Text())
				}
				if g := strings.Join(got, " "); g != s {
					t.Errorf("%s %q at %.0f°: read %q", f.name, s, a*180/math.Pi, g)
				}
			}
		}
	}
}

func TestHoleCountAndSolidity(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"B": 2, "8": 2, "e": 1, "4": 1, "A": 1, "o": 1, "t": 0, "1": 0, "i": 0, "%": 2}
	for _, g := range rz.faces[0].glyphs {
		if n, ok := want[g.r]; ok && g.holes != n {
			t.Errorf("%q: %d holes, want %d", g.r, g.holes, n)
		}
	}
	sq := [][]drawing.Point{{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}}}
	if s := solidity(sq); math.Abs(s-1) > 1e-12 {
		t.Errorf("square solidity %v", s)
	}
	L := [][]drawing.Point{{{X: 0, Y: 0}, {X: 2, Y: 0}, {X: 2, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 2}, {X: 0, Y: 2}}}
	if s := solidity(L); math.Abs(s-3.0/3.5) > 1e-12 {
		t.Errorf("L solidity %v, want %v", s, 3.0/3.5)
	}
}

// The hole and solidity checks compare rings pairwise, so clusters of
// many rings skip them (a page of 40,000 touching squares in one blob
// took 57 s past a 2 s deadline), and the hull sorts in n log n.
func TestShapeChecksBounded(t *testing.T) {
	rz, err := New(&junkOpts)
	if err != nil {
		t.Fatal(err)
	}
	r := &rec{opt: rz.opt}
	sq := func(x, y float64) []drawing.Point {
		return []drawing.Point{{X: x, Y: y}, {X: x + 0.9, Y: y}, {X: x + 0.9, Y: y + 0.9}, {X: x, Y: y + 0.9}}
	}
	c := &framed{x0: 0, y0: 0, x1: 9.9, y1: 9.9}
	for i := 0; i < 10; i++ {
		for j := 0; j < 10; j++ {
			c.rings = append(c.rings, sq(float64(i), float64(j)))
		}
	}
	for _, tp := range rz.faces[0].glyphs {
		r.mayMatch(c, tp)
	}
	if c.holesDone || c.solDone {
		t.Errorf("a cluster of %d rings ran the hole or solidity check", len(c.rings))
	}
	c.rings = c.rings[:maxShapeRings]
	r.mayMatch(c, rz.faces[0].glyphs[0])
	if !c.holesDone {
		t.Errorf("a cluster of %d rings skipped the hole check", len(c.rings))
	}
	// one ring of 200,000 points in descending x: quadratic sorting
	// would take minutes
	n := 200000
	ring := make([]drawing.Point, n)
	for k := range ring {
		a := math.Pi * float64(k) / float64(n)
		ring[k] = drawing.Point{X: math.Cos(a), Y: math.Sin(a)}
	}
	if s := solidity([][]drawing.Point{ring}); math.Abs(s-1) > 1e-6 {
		t.Errorf("half disc solidity %v", s)
	}
}
