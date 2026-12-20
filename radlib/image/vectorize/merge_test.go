package vectorize

import (
	"image"
	"math"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// arcSheet draws a sheet of 60 px cells, 86 to a row: singles arcs
// (2 px wide, r=25, 120°) that join nothing, then pairs of half circles
// on one circle, with 2 px gaps at 45° and 225°, that mergeArcs joins
// into circles.
func arcSheet(singles, pairs int) *image.Gray {
	const cell, cols = 60, 86
	n := singles + pairs
	rows := (n + cols - 1) / cols
	g := blank(cols*cell, rows*cell)
	const rot = math.Pi / 4
	gap := 2.0 / 25 / 2 // half the gap, in radians
	for k := 0; k < n; k++ {
		cx := float64(k%cols*cell + cell/2)
		cy := float64(k/cols*cell + cell/2)
		for y := int(cy) - 27; y <= int(cy)+27; y++ {
			for x := int(cx) - 27; x <= int(cx)+27; x++ {
				dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
				if d := math.Hypot(dx, dy); d < 24 || d > 26 {
					continue
				}
				a := math.Atan2(dy, dx)
				var in bool
				if k < singles {
					in = a >= 0 && a <= 2*math.Pi/3
				} else {
					a = math.Mod(a-rot+4*math.Pi, 2*math.Pi)
					in = a >= gap && a <= math.Pi-gap || a >= math.Pi+gap && a <= 2*math.Pi-gap
				}
				if in {
					g.Pix[y*g.Stride+x] = 0
				}
			}
		}
	}
	return g
}

func kinds(sh []Shape) map[Kind]int {
	c := map[Kind]int{}
	for _, s := range sh {
		c[s.Kind]++
	}
	return c
}

// Arcs that join one by one after many that join nothing: mergeArcs
// used to restart from the first arc after every join, which is cubic.
// The full-size sheet (4,998 singles, 2,499 pairs, 9,996 arcs) took
// 7m53s before the fix and 1.5 s after it; 4,000 arcs took about 30 s
// before and take about 0.5 s now (2.5 s with -race at half the size).
// The test checks the result at full size and that the time grows at
// most as n^1.6 from an eighth of the size (testutil.CheckGrowth), not
// the time itself, so a slow or busy machine does not fail it.
func TestTraceManyArcJoins(t *testing.T) {
	singles, pairs := 2000, 1000
	if testutil.RaceEnabled {
		singles, pairs = 1000, 500
	}
	if os.Getenv("VECTORIZE_FULL_SHEET") != "" {
		singles, pairs = 4998, 2499
	}
	g := arcSheet(singles, pairs)
	t0 := time.Now()
	res, err := Trace(g, nil)
	d := time.Since(t0)
	if err != nil {
		t.Fatal(err)
	}
	c := kinds(res.Shapes)
	t.Logf("%v: %v in %v", g.Bounds().Size(), c, d)
	if c[Circle] != pairs || c[Arc] != singles {
		t.Errorf("got %v, want %d circles and %d arcs", c, pairs, singles)
	}
	testutil.CheckGrowth(t, pairs/8, pairs, 1.6, func(n int) func() {
		g := arcSheet(2*n, n)
		return func() {
			if _, err := Trace(g, nil); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// When the merge budget runs out, merging stops and leaves the rest
// unjoined; the shapes are still valid.
func TestMergeBudget(t *testing.T) {
	var arcs []Shape
	for k := 0; k < 8; k++ {
		a := float64(k) * math.Pi / 4
		arcs = append(arcs, Shape{Kind: Arc, Center: Point{50, 50}, Radius: 20,
			Start: a, End: a + math.Pi/4})
	}
	for _, tc := range []struct {
		budget int64
		want   map[Kind]int
	}{
		{0, map[Kind]int{Arc: 8}},
		{1, map[Kind]int{Arc: 7}},
		{1 << 20, map[Kind]int{Circle: 1}},
	} {
		b := tc.budget
		got := kinds(mergeArcs(append([]Shape(nil), arcs...), 1, &b))
		if len(got) != len(tc.want) || got[Arc] != tc.want[Arc] || got[Circle] != tc.want[Circle] {
			t.Errorf("budget %d: got %v, want %v", tc.budget, got, tc.want)
		}
		if b < 0 {
			t.Errorf("budget %d: overspent to %d", tc.budget, b)
		}
	}
	lines := []Shape{
		{Kind: Line, P0: Point{0, 10}, P1: Point{10, 10}},
		{Kind: Line, P0: Point{10, 10}, P1: Point{20, 10}},
	}
	b := int64(0)
	if n := len(mergeCollinear(append([]Shape(nil), lines...), 2, 1, &b)); n != 2 {
		t.Errorf("mergeCollinear, budget 0: %d lines, want 2", n)
	}
	b = 100
	if n := len(mergeCollinear(append([]Shape(nil), lines...), 2, 1, &b)); n != 1 {
		t.Errorf("mergeCollinear, budget 100: %d lines, want 1", n)
	}
	if got := mergeBudget(DefaultMaxShapes); got != 4e8 {
		t.Errorf("mergeBudget(default) = %d", got)
	}
	if got := mergeBudget(math.MaxInt32); got <= 0 {
		t.Errorf("mergeBudget(MaxInt32) = %d", got)
	}
}
