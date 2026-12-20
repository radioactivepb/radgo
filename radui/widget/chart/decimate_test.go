package chart

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// drawRuns strokes runs on a white w×h surface at scale.
func drawRuns(runs [][]gfx.Point, w, h int, scale float64) *gfx.Surface {
	s := gfx.NewSurface(int(float64(w)*scale), int(float64(h)*scale))
	s.Clear(gfx.RGB(255, 255, 255))
	s.Scale(scale, scale)
	for _, r := range runs {
		if len(r) < 2 {
			continue
		}
		p := gfx.NewPath()
		p.MoveTo(r[0].X, r[0].Y)
		for _, q := range r[1:] {
			p.LineTo(q.X, q.Y)
		}
		s.Stroke(p, gfx.StrokeStyle{Width: 1.5, Join: gfx.RoundJoin, Cap: gfx.RoundCap}, gfx.RGB(0, 0, 200))
	}
	return s
}

// fullRuns is every point, split at gaps, with no decimation.
func fullRuns(s *Series, fx, fy func(float64) float64) [][]gfx.Point {
	var out [][]gfx.Point
	var cur []gfx.Point
	for i := range s.Len() {
		x, y := s.At(i)
		if !finite(fy(y)) {
			if len(cur) > 0 {
				out = append(out, cur)
			}
			cur = nil
			continue
		}
		cur = append(cur, gfx.Point{X: fx(x), Y: fy(y)})
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// inside checks that in every pixel column the ink of b (pixels more
// than half covered) lies within the ink of a, give or take tol
// pixels: decimation draws nothing the full draw does not.
func inside(a, b *gfx.Surface, tol int) error {
	w, h := a.Size()
	ext := func(s *gfx.Surface, x int) (top, bot int) {
		top, bot = h, -1
		for y := range h {
			if s.Pixel(x, y).R < 128 {
				top, bot = min(top, y), max(bot, y)
			}
		}
		return
	}
	for x := range w {
		at, ab := ext(a, x)
		bt, bb := ext(b, x)
		if bb >= 0 && (ab < 0 || bt < at-tol || bb > ab+tol) {
			return fmt.Errorf("column %d: ink from %d to %d, full draw %d to %d", x, bt, bb, at, ab)
		}
	}
	return nil
}

// colExtent returns, for each device pixel column, the smallest and
// largest y of the points in it.
func colExtent(runs [][]gfx.Point, scale float64) map[int][2]float64 {
	m := map[int][2]float64{}
	for _, r := range runs {
		for _, p := range r {
			c := int(math.Floor(p.X * scale))
			e, ok := m[c]
			if !ok {
				e = [2]float64{p.Y, p.Y}
			}
			m[c] = [2]float64{min(e[0], p.Y), max(e[1], p.Y)}
		}
	}
	return m
}

func abs(v int) int { return max(v, -v) }

// TestDecimateMatchesFullDraw draws a noisy series of 20,000 points
// with gaps, decimated and in full, and compares them column by
// column.
func TestDecimateMatchesFullDraw(t *testing.T) {
	const w, h = 300, 120
	rng := rand.New(rand.NewPCG(1, 2))
	s := NewSeries("noise", &SeriesOptions{Capacity: 20000})
	y := 0.0
	for i := range 20000 {
		y += rng.NormFloat64()
		v := y
		if i%5000 == 4999 {
			v = math.NaN()
		}
		s.Append(float64(i), v)
	}
	lo, hi, _ := s.yRange(0, s.Len())
	fx := func(x float64) float64 { return x / 20000 * w }
	fy := func(v float64) float64 { return h - (v-lo)/(hi-lo)*h }
	for _, scale := range []float64{1, 2} {
		d := decimator{exact: true} // simplify has its own test
		runs := d.runs(s, 0, s.Len(), fx, fy, scale)
		n := 0
		for _, r := range runs {
			n += len(r)
		}
		if len(runs) != 4 {
			t.Errorf("scale %v: %d runs, want 4", scale, len(runs))
		}
		if max := int(4*w*scale) + 8; n > max {
			t.Errorf("scale %v: %d points kept, want at most %d", scale, n, max)
		}
		// The points kept span the same range in every column as all
		// the points, so peaks and troughs are drawn where they are.
		dec, full := colExtent(runs, scale), colExtent(fullRuns(s, fx, fy), scale)
		if len(dec) != len(full) {
			t.Errorf("scale %v: %d columns, want %d", scale, len(dec), len(full))
		}
		for c, e := range full {
			if dec[c] != e {
				t.Errorf("scale %v column %d: y %v, want %v", scale, c, dec[c], e)
				break
			}
		}
		// The full draw is bolder by up to a logical pixel or two at the
		// edges: the partial coverage of hundreds of overlapping
		// segments adds up where four segments leave it partial. The
		// decimated line stays inside it.
		got := drawRuns(runs, w, h, scale)
		want := drawRuns(fullRuns(s, fx, fy), w, h, scale)
		if err := inside(want, got, 1); err != nil {
			t.Errorf("scale %v: %v", scale, err)
		}
	}
}

func TestDecimateSmall(t *testing.T) {
	s := NewSeries("a", nil)
	for i, v := range []float64{1, 5, 2, 8, 3, math.NaN(), 4, math.Inf(1), 6, 7} {
		s.Append(float64(i), v)
	}
	var d decimator
	id := func(v float64) float64 { return v * 10 }
	runs := d.runs(s, 0, s.Len(), id, id, 1)
	if len(runs) != 3 || len(runs[0]) != 5 || len(runs[1]) != 1 || len(runs[2]) != 2 {
		t.Fatalf("runs %v", runs)
	}
	// Every point in one column: first (also the lowest), highest, last.
	one := func(float64) float64 { return 0.25 }
	runs = d.runs(s, 0, 5, one, id, 1)
	if len(runs) != 1 || len(runs[0]) != 3 {
		t.Fatalf("one column %v", runs)
	}
	if r := runs[0]; r[0].Y != 10 || r[1].Y != 80 || r[2].Y != 30 {
		t.Errorf("column points %v", r)
	}
	// A spike far off the plot keeps the line going, at the guard.
	sp := NewSeries("spike", nil)
	for i, v := range []float64{1, 1e12, 2} {
		sp.Append(float64(i), v)
	}
	runs = d.runs(sp, 0, sp.Len(), id, id, 1)
	// It leaves the guard box and comes back: two runs.
	if len(runs) != 2 || len(runs[0]) != 2 || len(runs[1]) != 2 || runs[0][1].Y != guard || runs[1][0].Y != guard {
		t.Errorf("spike runs %v", runs)
	}
	// The cut keeps the line's direction, also from very far away.
	for _, c := range []struct {
		a, b, wa, wb gfx.Point
		ok           bool
	}{
		{gfx.Point{}, gfx.Point{X: 1e7, Y: 1e9}, gfx.Point{}, gfx.Point{X: 1e4, Y: guard}, true},
		{gfx.Point{X: 2, Y: -1e300}, gfx.Point{X: 3}, gfx.Point{X: 3 - 1e-294*1e6, Y: -guard}, gfx.Point{X: 3}, true},
		{gfx.Point{X: 5, Y: 1e300}, gfx.Point{X: 6, Y: -1e300}, gfx.Point{X: 5.5, Y: guard}, gfx.Point{X: 5.5, Y: -guard}, true},
		{gfx.Point{X: -math.MaxFloat64}, gfx.Point{X: math.MaxFloat64}, gfx.Point{X: -guard}, gfx.Point{X: guard}, true},
		{gfx.Point{X: -1e300, Y: 1e300}, gfx.Point{X: 1e300, Y: -1e300}, gfx.Point{X: -guard, Y: guard}, gfx.Point{X: guard, Y: -guard}, true},
		{gfx.Point{X: -1e17, Y: 1e17 + 50}, gfx.Point{X: 1e17, Y: -1e17 + 50}, gfx.Point{X: -guard + 48, Y: guard}, gfx.Point{X: guard, Y: -guard + 48}, true},
		{gfx.Point{X: 2e6}, gfx.Point{X: 3e6, Y: 5}, gfx.Point{}, gfx.Point{}, false},
		// Ends of very different size: y = -x + 1000 through the plot.
		{gfx.Point{X: -1e250, Y: 1e250 + 1000}, gfx.Point{X: 3e9, Y: -3e9 + 1000}, gfx.Point{X: -guard + 1000, Y: guard}, gfx.Point{X: guard, Y: -guard + 1000}, true},
		{gfx.Point{X: 2e6, Y: 2e6}, gfx.Point{X: 2e6, Y: -2e6}, gfx.Point{}, gfx.Point{}, false},
		{gfx.Point{X: 1, Y: 1}, gfx.Point{X: 1, Y: 1}, gfx.Point{X: 1, Y: 1}, gfx.Point{X: 1, Y: 1}, true},
	} {
		a, b, ok := clipSegment(c.a, c.b)
		near := func(p, q gfx.Point) bool { return math.Abs(p.X-q.X) < 1e-6 && math.Abs(p.Y-q.Y) < 1e-6 }
		if ok != c.ok || ok && (!near(a, c.wa) || !near(b, c.wb)) {
			t.Errorf("clipSegment(%v, %v) = %v %v %v, want %v %v %v", c.a, c.b, a, b, ok, c.wa, c.wb, c.ok)
		}
	}
	// A spike through the whole plot keeps its lines.
	sp2 := NewSeries("spikes", nil)
	for i, v := range []float64{0, 1e300, -1e300, 0} {
		sp2.Append(float64(i), v)
	}
	runs = d.runs(sp2, 0, sp2.Len(), id, id, 1)
	if len(runs) != 3 || len(runs[1]) != 2 || math.Abs(runs[1][0].X-15) > 1e-6 || runs[1][0].Y != guard || runs[1][1].Y != -guard {
		t.Errorf("spikes %v", runs)
	}
	if runs := d.runs(s, 3, 3, id, id, 1); len(runs) != 0 {
		t.Errorf("empty range %v", runs)
	}
}

func FuzzClipSegment(f *testing.F) {
	f.Add(0.0, 0.0, 1e7, 1e9)
	f.Add(5.0, 1e300, 6.0, -1e300)
	f.Fuzz(func(t *testing.T, ax, ay, bx, by float64) {
		for _, v := range []float64{ax, ay, bx, by} {
			if !finite(v) {
				return // runs never passes these
			}
		}
		a, b, ok := clipSegment(gfx.Point{X: ax, Y: ay}, gfx.Point{X: bx, Y: by})
		if !ok {
			return
		}
		for _, p := range []gfx.Point{a, b} {
			if !finite(p.X) || !finite(p.Y) || math.Abs(p.X) > guard*(1+1e-9) || math.Abs(p.Y) > guard*(1+1e-9) {
				t.Fatalf("clipSegment(%v,%v %v,%v) = %v %v", ax, ay, bx, by, a, b)
			}
		}
	})
}

// TestClipFarLines clips lines through a point near the plot whose
// ends are far out, one up to 1e297 away, and checks that the clipped
// line still passes that point, within what the nearer end's precision
// allows.
func TestClipFarLines(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for range 5000 {
		p := gfx.Point{X: rng.Float64()*2000 - 1000, Y: rng.Float64()*2000 - 1000}
		sin, cos := math.Sincos(rng.Float64() * 2 * math.Pi)
		r1 := math.Pow(10, 7+rng.Float64()*290)
		r2 := math.Pow(10, 7+rng.Float64()*10)
		a := gfx.Point{X: p.X + r1*cos, Y: p.Y + r1*sin}
		b := gfx.Point{X: p.X - r2*cos, Y: p.Y - r2*sin}
		if rng.IntN(2) == 0 {
			a, b = b, a
		}
		ca, cb, ok := clipSegment(a, b)
		if !ok {
			t.Fatalf("line through %v from %v to %v dropped", p, a, b)
		}
		// Distance from p to the clipped line.
		dx, dy := cb.X-ca.X, cb.Y-ca.Y
		d := math.Abs(dx*(ca.Y-p.Y)-dy*(ca.X-p.X)) / math.Hypot(dx, dy)
		if tol := max(1e-3, 8*r2*0x1p-52); d > tol {
			t.Fatalf("line through %v from %v to %v: clipped %v %v is %v away (tolerance %v)", p, a, b, ca, cb, d, tol)
		}
	}
}

// segDist is the distance from r to segment p-q.
func segDist(r, p, q gfx.Point) float64 {
	dx, dy := q.X-p.X, q.Y-p.Y
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(r.X-p.X, r.Y-p.Y)
	}
	t := max(0, min(1, ((r.X-p.X)*dx+(r.Y-p.Y)*dy)/l2))
	return math.Hypot(r.X-p.X-t*dx, r.Y-p.Y-t*dy)
}

// TestSimplify checks that every point simplify leaves out is within
// the tolerance of the line between the kept points around it, that
// ends are kept, and that a smooth curve loses most of its points.
func TestSimplify(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for _, kind := range []string{"sine", "walk", "steps"} {
		var run []gfx.Point
		y := 0.0
		for i := range 3000 {
			switch kind {
			case "sine":
				y = 100 * math.Sin(float64(i)/300)
			case "walk":
				y += rng.NormFloat64()
			case "steps":
				y = float64(i / 100 * 10)
			}
			run = append(run, gfx.Point{X: float64(i) / 4, Y: y})
		}
		orig := append([]gfx.Point(nil), run...)
		var d decimator
		const tol = 0.1
		out := d.simplify(run, tol)
		if out[0] != orig[0] || out[len(out)-1] != orig[len(orig)-1] {
			t.Fatalf("%s: ends not kept", kind)
		}
		k := 0
		for _, p := range orig {
			for k < len(out)-1 && out[k+1].X <= p.X {
				k++
			}
			if p == out[k] {
				continue
			}
			if dd := segDist(p, out[k], out[min(k+1, len(out)-1)]); dd > tol+1e-9 {
				t.Fatalf("%s: point %v is %v from the line", kind, p, dd)
			}
		}
		t.Logf("%s: %d of %d points kept", kind, len(out), len(orig))
		if kind != "walk" && len(out) > len(orig)/10 {
			t.Errorf("%s: %d of %d points kept", kind, len(out), len(orig))
		}
	}
}
