package outlinetext

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// cutter draws letters as a PostScript printer driver plots them: each
// glyph is cut into bands at the heights where its shape changes (the top
// and bottom of a counter, the start of an arm), every piece is a polygon
// of its own, and each polygon's corners are rounded to the driver's grid
// by themselves, so the edges of neighbours match only to within a step.
type cutter struct {
	grid     float64 // coordinate step; 0 leaves coordinates as they are
	vertical bool    // cut into upright bands instead of level ones
	overlap  float64 // how far the pieces run into each other
	rnd      *rand.Rand
}

// cut returns the pieces of rings (nonzero rule), one ring each.
func (c cutter) cut(rings [][]drawing.Point) [][]drawing.Point {
	flip := func(p drawing.Point) drawing.Point {
		if c.vertical {
			return drawing.Point{X: p.Y, Y: p.X}
		}
		return p
	}
	var edges []edge
	var ys []float64
	for _, r := range rings {
		for i := range r {
			p, q := flip(r[i]), flip(r[(i+1)%len(r)])
			edges = appendEdge(edges, p, q)
			ys = append(ys, p.Y)
		}
	}
	sort.Float64s(ys)
	type span struct{ l0, r0, l1, r1 float64 } // at the slab's bottom and top
	type piece struct {
		left, right []drawing.Point
		last        span
	}
	var open, done []*piece
	for k := 0; k+1 < len(ys); k++ {
		y0, y1 := ys[k], ys[k+1]
		if y1-y0 < 1e-9 {
			continue
		}
		mid := (y0 + y1) / 2
		var es []edge
		for _, e := range edges {
			if e.y0 <= y0+1e-12 && e.y1 >= y1-1e-12 {
				es = append(es, e)
			}
		}
		sort.Slice(es, func(i, j int) bool { return es[i].crossX(mid) < es[j].crossX(mid) })
		var spans []span
		wind, from := 0, 0
		for i, e := range es {
			if wind == 0 {
				from = i
			}
			if wind += e.dir; wind == 0 {
				spans = append(spans, span{es[from].crossX(y0), e.crossX(y0), es[from].crossX(y1), e.crossX(y1)})
			}
		}
		// a piece goes on while its band meets exactly one band of the
		// next slab and that one meets no other
		meets := func(a, b span) bool { return math.Min(a.r1, b.r0)-math.Max(a.l1, b.l0) > 1e-9 }
		var next []*piece
		used := make([]bool, len(spans))
		for _, p := range open {
			hit, n := -1, 0
			for i, s := range spans {
				if meets(p.last, s) {
					hit = i
					n++
				}
			}
			m := 0
			if n == 1 {
				for _, q := range open {
					if meets(q.last, spans[hit]) {
						m++
					}
				}
			}
			// a sudden change of width (an arm) starts a new piece too
			if n == 1 && m == 1 && math.Abs(p.last.l1-spans[hit].l0)+math.Abs(p.last.r1-spans[hit].r0) < 0.05 {
				s := spans[hit]
				used[hit] = true
				p.left = append(p.left, drawing.Point{X: s.l1, Y: y1})
				p.right = append(p.right, drawing.Point{X: s.r1, Y: y1})
				p.last = s
				next = append(next, p)
			} else {
				done = append(done, p)
			}
		}
		for i, s := range spans {
			if !used[i] {
				next = append(next, &piece{
					left:  []drawing.Point{{X: s.l0, Y: y0 - c.overlap}, {X: s.l1, Y: y1}},
					right: []drawing.Point{{X: s.r0, Y: y0 - c.overlap}, {X: s.r1, Y: y1}},
					last:  s,
				})
			}
		}
		open = next
	}
	done = append(done, open...)
	var out [][]drawing.Point
	for _, p := range done {
		ring := append([]drawing.Point(nil), p.left...)
		for i := len(p.right) - 1; i >= 0; i-- {
			ring = append(ring, p.right[i])
		}
		for i := range ring {
			ring[i] = flip(ring[i])
		}
		out = append(out, ring)
	}
	return out
}

// round moves a piece's corners onto the grid, each piece with a rounding
// of its own, and drops corners that fall together.
func (c cutter) round(ring []drawing.Point) []drawing.Point {
	if c.grid <= 0 {
		return ring
	}
	jx, jy := (c.rnd.Float64()-0.5)*0.4, (c.rnd.Float64()-0.5)*0.4
	var out []drawing.Point
	for _, p := range ring {
		q := drawing.Point{X: math.Round(p.X/c.grid+jx) * c.grid, Y: math.Round(p.Y/c.grid+jy) * c.grid}
		if n := len(out); n == 0 || out[n-1] != q {
			out = append(out, q)
		}
	}
	return out
}

// thin reports whether a piece is a bar such as a plotted line, which the
// caller marks as a strip.
func thin(ring []drawing.Point, maxW float64) bool {
	if len(ring) != 4 {
		return false
	}
	a, b := ring[0].Dist(ring[1]), ring[1].Dist(ring[2])
	return math.Min(a, b) <= maxW && math.Abs(ring[0].Dist(ring[2])-ring[1].Dist(ring[3])) < 0.1*math.Max(a, b)
}

// plot draws s with face f as the driver does.
func (c cutter) plot(f *face, s string, em, a float64, at drawing.Point) []Poly {
	var polys []Poly
	x := 0.0
	for _, r := range s {
		g := f.byRune[string(r)]
		if g == nil {
			x += f.spaceAdv * em
			continue
		}
		rings := make([][]drawing.Point, len(g.rings))
		for i, rg := range g.rings {
			for _, p := range rg {
				rings[i] = append(rings[i], unrotPt(drawing.Point{X: x + p.X*em, Y: p.Y * em}, a).Add(at))
			}
		}
		// the band heights change with the angle, as in the driver, which
		// cuts in its own device space
		for _, ring := range c.cut(scaleRings(rings, 1/em)) {
			ring = c.round(scaleRings([][]drawing.Point{ring}, em)[0])
			if len(ring) < 3 || math.Abs(ringArea(ring)) < 1e-6 {
				continue
			}
			polys = append(polys, Poly{Rings: [][]drawing.Point{ring}, Key: "k", Tag: len(polys), Strip: thin(ring, 0.2*em)})
		}
		x += g.adv * em
	}
	return polys
}

func scaleRings(rings [][]drawing.Point, s float64) [][]drawing.Point {
	out := make([][]drawing.Point, len(rings))
	for i, r := range rings {
		for _, p := range r {
			out[i] = append(out[i], drawing.Point{X: p.X * s, Y: p.Y * s})
		}
	}
	return out
}

func readAll(t testing.TB, rz *Recognizer, polys []Poly) (string, []Run) {
	t.Helper()
	runs, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range runs {
		got = append(got, r.Text())
	}
	return strings.Join(got, "|"), runs
}

// plotOpts are the options an app that converts plots uses, in points.
var plotOpts = Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 1.8, TouchEps: 0.07}

// Deciding which polygons touch is bounded: rings one inside the other all
// have touching boxes, so every pair of them is a candidate.
func TestTouchBounded(t *testing.T) {
	rz, err := New(&plotOpts)
	if err != nil {
		t.Fatal(err)
	}
	var polys []Poly
	for i := range 3000 {
		r := 5 + float64(i)*0.1
		var o, in []drawing.Point
		for k := range 200 {
			a := 2 * math.Pi * float64(k) / 200
			p := drawing.Point{X: math.Cos(a), Y: math.Sin(a)}
			o = append(o, p.Scale(r))
			in = append(in, p.Scale(r-0.01))
		}
		polys = append(polys, Poly{Rings: [][]drawing.Point{o, in}, Key: "k", Tag: i})
	}
	d := testutil.Cost(func() {
		if _, err := rz.Recognize(polys); err != nil {
			t.Fatal(err)
		}
	})
	if d > testutil.Scale(10*time.Second) {
		t.Errorf("3,000 nested rings took %v", d)
	}
}

// The pieces of every glyph cover what the glyph covers, and what they
// look like together has the glyph's counters.
func TestCutLettersKeepCounters(t *testing.T) {
	rz, err := New(&plotOpts)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range testFaces(t, rz) {
		for _, g := range f.glyphs {
			if cedilla(g.r) {
				continue // none or one counter, as the hook is drawn
			}
			for _, vert := range []bool{false, true} {
				for _, deg := range []float64{0, 90} {
					for _, capH := range []float64{2.5, 4.56, 9, 20} {
						if g.mark != nil && capH < 3 {
							continue // an accent of a millimetre closes to a counter
						}
						// cap height in points on a 0.06 pt grid
						c := cutter{grid: 0.06, vertical: vert, rnd: rand.New(rand.NewSource(1))}
						cl := &framed{}
						n := 0
						for _, r := range c.cut(putRings(g.rings, 1, deg, 0, 0, 0)) {
							r = c.round(scaleRings([][]drawing.Point{r}, capH/f.capH)[0])
							cl.rings = append(cl.rings, r)
							cl.ends = append(cl.ends, len(cl.rings))
							n++
						}
						if n < 2 {
							continue // one piece: no seams
						}
						b := clusterOf(cl.rings)
						b.ends, b.seam = cl.ends, plotOpts.TouchEps
						if !b.holesMatch(func(n int) bool { return holesOK(n, g) || n == holeCount(g.rings) }) {
							t.Errorf("%s %q at %v°, cap %v pt, upright bands %v: %d counters in %d pieces, want %d",
								f.name, g.r, deg, capH, vert, b.assembled().holes, n, holeCount(g.rings))
						}
					}
				}
			}
		}
	}
}

// Every character reads back inside a label when the driver has cut it into
// pieces.
func TestCutLetters(t *testing.T) {
	rz, err := New(&plotOpts)
	if err != nil {
		t.Fatal(err)
	}
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789" +
		"!\"#$%&'()*+,-./:;=?@"
	capHs := []float64{2.5, 4.56, 9}
	if testing.Short() || testutil.RaceEnabled {
		capHs = capHs[1:2]
	}
	// The labels share nothing but the recognizer, which is safe for
	// concurrent use: each face, cut and angle on a processor of its own.
	for _, f := range rz.faces[:2] {
		for _, vert := range []bool{false, true} {
			for _, a := range []float64{0, math.Pi / 2} {
				t.Run(fmt.Sprintf("%s at %.0f°, upright bands %v", f.name, a*180/math.Pi, vert), func(t *testing.T) {
					t.Parallel()
					bad := map[string]int{}
					reads := 0
					for _, capH := range capHs {
						c := cutter{grid: 0.06, vertical: vert, rnd: rand.New(rand.NewSource(1))}
						for _, r := range chars {
							s := "N" + string(r) + "E"
							if capH < 3 && strings.ContainsRune("%@&", r) {
								continue // too fine for the grid: may be left as drawn
							}
							if strings.ContainsRune("&", r) {
								s = "R & D"
							}
							got, _ := readAll(t, rz, c.plot(f, s, capH/f.capH, a, drawing.Point{X: 100.3, Y: 50.7}))
							reads++
							if r == 'I' || r == 'l' {
								got = strings.NewReplacer("I", s[1:2], "l", s[1:2]).Replace(got) // the same bar
							}
							if got != s {
								bad[string(r)]++
								t.Errorf("%s cap %v pt at %.0f°, upright bands %v: %q read as %q", f.name, capH, a*180/math.Pi, vert, s, got)
							}
						}
					}
					t.Logf("%d labels, wrong by character: %v", reads, bad)
				})
			}
		}
	}
}
