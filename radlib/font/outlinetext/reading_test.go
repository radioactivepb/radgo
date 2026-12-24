package outlinetext

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"slices"
	"strings"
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

// split returns polys with every edge cut into equal parts, so that each
// ring has n points or a few more.
func split(polys []Poly, n int) []Poly {
	out := make([]Poly, len(polys))
	for i, p := range polys {
		out[i] = p
		out[i].Rings = nil
		for _, r := range p.Rings {
			k := (n + len(r) - 1) / len(r)
			var q []drawing.Point
			for j, a := range r {
				d := r[(j+1)%len(r)].Sub(a)
				for m := range k {
					q = append(q, a.Add(d.Scale(float64(m)/float64(k))))
				}
			}
			out[i].Rings = append(out[i].Rings, q)
		}
	}
	return out
}

// A counter that is a polygon of its own cuts its hole too when there are
// too many edges to tell whether the two touch.
func TestRingPerPolygonManyEdges(t *testing.T) {
	rz := newPlot(t)
	for _, f := range rz.faces[:2] {
		for _, s := range []string{"BOARD 40", "ABDOPQR"} {
			polys := split(ringPolys(layout(f, s, 10, 0, drawing.Point{X: 100, Y: 50}, "k")), 1500)
			wantText(t, rz, f.name+" "+s, s, polys)
		}
	}
	ellipse := func(rx, ry float64) Poly {
		var r []drawing.Point
		for i := range 800 {
			sin, cos := math.Sincos(2 * math.Pi * float64(i) / 800)
			r = append(r, drawing.Point{X: 3.9 + rx*cos, Y: 3.44 + ry*sin})
		}
		return Poly{Rings: [][]drawing.Point{r}, Key: "k"}
	}
	wantText(t, rz, "ellipses", "O", []Poly{ellipse(3.4, 3.55), ellipse(2.4, 2.8)})
}

// Nor does it matter that other shapes of the page have used up the work
// allowed for finding which polygons touch.
func TestRingPerPolygonNoWorkLeft(t *testing.T) {
	rz := newPlot(t)
	var squares []Poly
	for i := range 6000 {
		d := 0.2 * float64(i)
		squares = append(squares, Poly{Rings: [][]drawing.Point{rect(d, d, 3000-d, 3000-d)}, Key: "k"})
	}
	at := drawing.Point{X: 5000, Y: 50}
	wantText(t, rz, "a polygon per ring", "BOARD 40",
		append(ringPolys(layout(rz.faces[0], "BOARD 40", 10, 0, at, "k")), squares...))
	c := cutter{grid: 0.06, rnd: rand.New(rand.NewSource(1))}
	wantText(t, rz, "cut", "BOARD 40", append(c.plot(rz.faces[0], "BOARD 40", 10, 0, at), squares...))
}

// A counter cuts a hole in every copy of its letter's outline: some
// programs draw a letter twice, a little apart, to make it bold.
func TestRingPerPolygonDrawnTwice(t *testing.T) {
	rz := newPlot(t)
	for _, d := range []drawing.Point{{}, {X: 0.1}, {X: 0.1, Y: 0.1}} {
		polys := ringPolys(layout(rz.faces[0], "BOARD 40", 10, 0, drawing.Point{X: 100, Y: 50}, "k"))
		for _, p := range layout(rz.faces[0], "BOARD 40", 10, 0, drawing.Point{X: 100, Y: 50}.Add(d), "k") {
			outer := p.Rings[0]
			for _, r := range p.Rings {
				if math.Abs(ringArea(r)) > math.Abs(ringArea(outer)) {
					outer = r
				}
			}
			polys = append(polys, Poly{Rings: [][]drawing.Point{outer}, Key: "k"})
		}
		wantText(t, rz, "twice", "BOARD 40", polys)
		slices.Reverse(polys)
		wantText(t, rz, "twice, reversed", "BOARD 40", polys)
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

// odd is a filled shape of a letter's size that is in no font.
func odd(x, y, em float64) Poly {
	var r []drawing.Point
	for _, p := range [][2]float64{{0, 0}, {0.6, 0}, {0.6, 0.45}, {0.3, 0.7}, {0, 0.45}} {
		r = append(r, drawing.Point{X: x + p[0]*em, Y: y + p[1]*em})
	}
	return Poly{Rings: [][]drawing.Point{r}, Key: "k"}
}

// Words of which a good part does not read, such as a logo, give no text.
func TestPartWordsStay(t *testing.T) {
	rz := newPlot(t)
	f := rz.faces[0]
	const em = 10
	word := func(s string, wide float64) []Poly { // "*" is an odd shape
		var polys []Poly
		x := 100.0
		for _, r := range s {
			if r == '*' {
				polys = append(polys, odd(x+0.05*em, 50, em))
				x += 0.7 * em
				continue
			}
			g := layout(f, string(r), em, 0, drawing.Point{}, "k")
			for _, p := range g {
				for _, ring := range p.Rings {
					for k := range ring {
						ring[k].X *= wide
					}
				}
			}
			polys = append(polys, moved(g, drawing.Point{X: x, Y: 50})...)
			x += f.byRune[string(r)].adv * wide * em
		}
		return polys
	}
	wantText(t, rz, "a whole word", "BARK", word("BARK", 1))
	wantText(t, rz, "a word with one odd letter", "BA|RK", word("BA*RK", 1))
	wantText(t, rz, "a word with two odd letters", "", word("BA**RK", 1))
	wantText(t, rz, "a wide word with one odd letter", "", word("BA*RK", 1.16))
}

// Letters whose boxes overlap but not their outlines are two shapes.
func TestLeaningLetters(t *testing.T) {
	rz := newPlot(t)
	f := rz.faces[0]
	for _, c := range []struct {
		l, r string
		kern float64
	}{{"P", ".", 0.13}, {"7", ".", 0.12}, {"T", "o", 0.12}, {"F", ",", 0.15}, {"A", "V", 0.09}} {
		x := (f.byRune["N"].adv + f.byRune[c.l].adv - c.kern) * 10
		polys := layout(f, "N"+c.l, 10, 0, drawing.Point{}, "k")
		polys = append(polys, layout(f, c.r+"2", 10, 0, drawing.Point{X: x}, "k")...)
		s := "N" + c.l + c.r + "2"
		wantText(t, rz, s, s, polys)
	}
}

// stretched returns s laid out with each letter's shape sx times as wide
// and sy times as high as the template font's.
func stretched(f *face, s string, sx, sy float64) []Poly {
	polys := layout(f, s, 10, 0, drawing.Point{}, "k")
	for _, p := range polys {
		for _, r := range p.Rings {
			for k := range r {
				r[k].X, r[k].Y = r[k].X*sx, r[k].Y*sy
			}
		}
	}
	return polys
}

// Letters with the same shape as capitals and small letters are read as
// capitals, although in a font a little wider than the template font they
// fit the small ones a bit better.
func TestSameCase(t *testing.T) {
	rz := newPlot(t)
	for _, s := range []string{"SOV", "VSO", "XZ"} {
		wantText(t, rz, s, s, stretched(rz.faces[1], s, 1.1, 1))
	}
}

// A dot half way up a line is no hyphen.
func TestDotIsNoHyphen(t *testing.T) {
	rz := newPlot(t)
	for _, f := range rz.faces[:2] {
		for _, d := range []float64{0.1, 0.12, 0.14, 0.16, 0.18, 0.2, 0.22} {
			polys := layout(f, "AB", 10, 0, drawing.Point{}, "k")
			polys = append(polys, layout(f, "CD", 10, 0, drawing.Point{X: 17.5}, "k")...)
			polys = append(polys, Poly{Rings: [][]drawing.Point{circle(15.4, 2.8, 5*d, false)}, Key: "k"})
			for i := range polys {
				polys[i].Tag = i
			}
			if got, _ := readAll(t, rz, polys); strings.Contains(got, "-") {
				t.Errorf("%s, dot of %v em: read %q", f.name, d, got)
			}
		}
	}
}

// A "Q" as Arial has it, with a tail that hardly leaves the baseline.
func TestShortTailQ(t *testing.T) {
	rz := newPlot(t)
	for _, f := range rz.faces[:2] {
		for _, s := range []string{"Q1", "QTY"} {
			polys := layout(f, "O"+s[1:], 10, 0, drawing.Point{}, "k")
			polys = append(polys, Poly{Rings: [][]drawing.Point{band(4.4, 1.6, 6.6, -0.2, 0.8)}, Key: "k"})
			wantText(t, rz, f.name+" "+s, s, polys)
		}
	}
}

// Fonts set ":", "+" and "°" at different heights.
func TestMarksOffBaseline(t *testing.T) {
	rz := newPlot(t)
	f := rz.faces[0]
	for _, c := range []struct{ l, m, r string }{{"12", ":", "30"}, {"5", "+", "5"}, {"25", "°", "C"}} {
		for _, dy := range []float64{-0.09, -0.07, 0.07, 0.09} {
			x := 0.0
			var polys []Poly
			for i, s := range []string{c.l, c.m, c.r} {
				at := drawing.Point{X: x}
				if i == 1 {
					at.Y = dy * 10
				}
				polys = append(polys, layout(f, s, 10, 0, at, "k")...)
				for _, r := range s {
					x += 10 * f.byRune[string(r)].adv
				}
			}
			s := c.l + c.m + c.r
			wantText(t, rz, s, s, polys)
		}
	}
}

// A sign beyond ASCII can be half of a touching pair like a letter or a
// digit, or "10KΩ" set tight reads "10KC" and "5µA" "5uA" (#321).
func TestTouchingSigns(t *testing.T) {
	rz := newPlot(t)
	for _, c := range []struct {
		face  int
		s     string
		tight float64 // em taken off every advance
	}{
		{0, "10KΩ", 0.05}, {0, "5µA", 0.05}, {1, "1Ø6", 0.1}, {1, "H°3", 0.081},
		{1, "2±M", 0.061}, {0, "2m²", 0.092}, {0, "2m³", 0.093},
	} {
		f := rz.faces[c.face]
		var polys []Poly
		x := 0.0
		for _, r := range c.s {
			polys = append(polys, layout(f, string(r), 13, 0, drawing.Point{X: 100 + x, Y: 50}, "k")...)
			x += (f.byRune[string(r)].adv - c.tight) * 13
		}
		wantText(t, rz, f.name, c.s, polys)
	}
}
