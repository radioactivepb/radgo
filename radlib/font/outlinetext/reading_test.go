package outlinetext

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func newPlot(t *testing.T) *Recognizer {
	t.Helper()
	rz, err := New(&plotOpts)
	if err != nil {
		t.Fatal(err)
	}
	return rz
}

// wantText fails unless polys read as want and nothing else.
func wantText(t *testing.T, rz *Recognizer, what, want string, polys []Poly) {
	t.Helper()
	for i := range polys {
		polys[i].Tag = i
	}
	if got, _ := readAll(t, rz, polys); got != want {
		t.Errorf("%s: read %q, want %q", what, got, want)
	}
}

// moved returns polys moved by d.
func moved(polys []Poly, d drawing.Point) []Poly {
	out := make([]Poly, len(polys))
	for i, p := range polys {
		out[i] = p
		out[i].Rings = nil
		for _, r := range p.Rings {
			q := make([]drawing.Point, len(r))
			for k := range r {
				q[k] = r[k].Add(d)
			}
			out[i].Rings = append(out[i].Rings, q)
		}
	}
	return out
}

// ringPolys gives every ring a polygon of its own.
func ringPolys(polys []Poly) []Poly {
	var out []Poly
	for _, p := range polys {
		for _, r := range p.Rings {
			out = append(out, Poly{Rings: [][]drawing.Point{r}, Key: p.Key, Tag: len(out)})
		}
	}
	return out
}

// What one character looks like has no say in the next: "S" before "$", or
// "2" before "²", is no reason to read either as the other.
func TestLookalikesInOneLine(t *testing.T) {
	rz := newPlot(t)
	for _, s := range []string{"2 m²", "3 m³", "a²", "COST $5", "ISO 9001 $20", "(a) {b}"} {
		wantText(t, rz, s, s, layout(rz.faces[0], s, 10, 0, drawing.Point{X: 100, Y: 50}, "k"))
	}
}

// Words that look like others the other way up, or partly do, read right
// at every angle.
func TestUpsideDownWords(t *testing.T) {
	rz := newPlot(t)
	for fi, words := range [][]string{
		{"sun", "so", "I/O", "80%", "a:b", "QO", "Type", "Ø20"},
		{"now", "cos", "10%", "Type"},
	} {
		for _, s := range words {
			for _, a := range []float64{0, math.Pi / 2, math.Pi, -math.Pi / 2} {
				polys := layout(rz.faces[fi], s, 10, a, drawing.Point{X: 100, Y: 50}, "k")
				got, runs := readAll(t, rz, polys)
				if got != s || math.Abs(runs[0].Angle-a) > 1e-9 {
					t.Errorf("%s %q at %.0f°: read %q", rz.faces[fi].name, s, a*180/math.Pi, got)
				}
			}
		}
	}
}

// Pieces that share an edge are one shape at TouchEps 0, although each has
// its own rounding of that edge.
func TestAbuttingPieces(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	f := rz.faces[0]
	rnd := rand.New(rand.NewSource(1))
	n := 300
	if testing.Short() || testutil.RaceEnabled {
		n = 60
	}
	for range n {
		em := 2 + 40*rnd.Float64()
		at := drawing.Point{X: 5000 * rnd.Float64(), Y: 5000 * rnd.Float64()}
		var polys []Poly
		// x, y, width and height: the far sides are sums, as in a plot file
		bar := func(x, y, w, h float64) {
			x, y, w, h = at.X+x*em, at.Y+y*em, w*em, h*em
			polys = append(polys, Poly{Rings: [][]drawing.Point{rect(x, y, x+w, y+h)}, Key: "k"})
		}
		bar(0.079, 0, 0.093, 0.688)
		bar(0.079+0.093, 0.319, 0.378, 0.078)
		bar(0.079+0.093+0.378, 0, 0.093, 0.688)
		x := f.byRune["H"].adv
		bar(x+0.082, 0, 0.093, 0.688)
		bar(x+0.082+0.093, 0, 0.429, 0.076)
		bar(x+0.082+0.093, 0.324, 0.389, 0.076)
		bar(x+0.082+0.093, 0.612, 0.407, 0.076)
		x += f.byRune["E"].adv
		polys = append(polys, layout(f, "8", em, 0, at.Add(drawing.Point{X: x * em}), "k")...)
		wantText(t, rz, "HE8", "HE8", polys)
	}
}

// A counter that is a polygon of its own cuts a hole like one that is a
// ring of the letter's polygon.
func TestRingPerPolygon(t *testing.T) {
	rz := newPlot(t)
	for _, f := range rz.faces[:2] {
		for _, s := range []string{"BOARD 40", "0689", "ABDOPQR", "a@b"} {
			polys := ringPolys(layout(f, s, 10, 0, drawing.Point{X: 100, Y: 50}, "k"))
			wantText(t, rz, f.name+" "+s, s, polys)
			slices.Reverse(polys)
			wantText(t, rz, f.name+" "+s+" reversed", s, polys)
		}
	}
	// a hole, an island in it and a hole in that; two squares that touch
	r := &rec{polys: []Poly{
		{Rings: [][]drawing.Point{rect(2, 2, 8, 8)}}, {Rings: [][]drawing.Point{rect(0, 0, 10, 10)}},
		{Rings: [][]drawing.Point{rect(3, 3, 7, 7)}}, {Rings: [][]drawing.Point{rect(4, 4, 6, 6)}},
		{Rings: [][]drawing.Point{rect(10, 1, 12, 9)}}, {Rings: [][]drawing.Point{rect(5, 9, 6, 10)}},
	}}
	r.makeBlobs()
	if len(r.blobs) != 1 {
		t.Fatalf("%d blobs", len(r.blobs))
	}
	want := [][]int{{1, 0}, {2, 3}, {4}, {5}}
	if got := r.blobs[0].ink; !slices.EqualFunc(got, want, slices.Equal[[]int]) {
		t.Errorf("ink %v, want %v", got, want)
	}
}

// Rings without a point take time to pass over, so they count toward the
// limit on the work of finding which polygons touch, and a deadline stops
// that work.
func TestTouchEmptyRings(t *testing.T) {
	rz := newPlot(t)
	const n = 200
	empty := make([][]drawing.Point, 200000)
	polys := make([]Poly, n)
	for i := range polys {
		// L shapes one inside the elbow of the other
		d := float64(i)
		rings := append([][]drawing.Point{{{X: d, Y: d}, {X: 1000, Y: d}, {X: 1000, Y: d + 0.1}, {X: d + 0.1, Y: d + 0.1}, {X: d + 0.1, Y: 1000}, {X: d, Y: 1000}}}, empty...)
		polys[i] = Poly{Rings: rings, Key: "k", Tag: i}
	}
	t0 := time.Now()
	if _, err := rz.Recognize(polys); err != nil {
		t.Fatal(err)
	}
	full := time.Since(t0)
	if full > testutil.Scale(5*time.Second) {
		t.Errorf("took %v", full)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	t0 = time.Now()
	if _, err := rz.RecognizeContext(ctx, polys); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline: %v", err)
	}
	t.Logf("%v; with a 20 ms deadline %v", full, time.Since(t0))
}

// A toucher looks at the context as its work goes on, not only between
// polygons.
func TestTouchStops(t *testing.T) {
	done := make(chan struct{})
	close(done)
	tc := &toucher{rec: &rec{done: done}}
	p := make([][]drawing.Point, touchStep)
	tc.rings(p, p, [4]float64{}, [4]float64{}, 0)
	if tc.spend(1) {
		t.Error("goes on after the context is done")
	}
	if tc.work < 2*touchStep {
		t.Errorf("work %d for %d empty rings", tc.work, 2*touchStep)
	}
}
