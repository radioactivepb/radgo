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
		var d decimator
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
	// The cut keeps the line's direction: (0, 0) to (1e7, 1e9) leaves
	// the guard box at (1e4, 1e6).
	a, b, ok := clipSegment(gfx.Point{}, gfx.Point{X: 1e7, Y: 1e9})
	if !ok || a != (gfx.Point{}) || math.Abs(b.X-1e4) > 1e-6 || b.Y != guard {
		t.Errorf("clipSegment = %v %v %v", a, b, ok)
	}
	if _, _, ok := clipSegment(gfx.Point{X: 2e6, Y: 0}, gfx.Point{X: 3e6, Y: 5}); ok {
		t.Error("segment outside the box kept")
	}
	if _, _, ok := clipSegment(gfx.Point{X: -math.MaxFloat64, Y: 0}, gfx.Point{X: math.MaxFloat64, Y: 0}); !ok {
		t.Error("huge segment through the box dropped")
	}
	if runs := d.runs(s, 3, 3, id, id, 1); len(runs) != 0 {
		t.Errorf("empty range %v", runs)
	}
}
