package drawing

import (
	"math"
	"slices"
	"testing"
)

// FuzzBulgeArc checks that BulgeArc never panics, and that for
// well-conditioned input the arc passes through both points and sweeps
// 4·atan(|bulge|) counter-clockwise.
func FuzzBulgeArc(f *testing.F) {
	f.Add(1.0, 0.0, 0.0, 1.0, math.Tan(math.Pi/8))
	f.Add(0.0, 0.0, 10.0, 0.0, -1.0)
	f.Add(1.0, 1.0, 1.0, 1.0, 0.5)
	f.Add(0.0, 0.0, 1.0, 0.0, 0.0)
	f.Add(-1e308, 0.0, 1e308, 0.0, 1.0)
	f.Fuzz(func(t *testing.T, x1, y1, x2, y2, b float64) {
		p1, p2 := Point{x1, y1}, Point{x2, y2}
		c, r, a1, a2 := BulgeArc(p1, p2, b)
		for _, v := range []float64{c.X, c.Y, r, a1, a2} {
			if math.IsInf(v, 0) || math.IsNaN(v) {
				return // documented for degenerate input
			}
		}
		if a1 < -180 || a1 > 180 || a2 < -180 || a2 > 180 {
			t.Fatalf("angles %v %v outside [-180, 180]", a1, a2)
		}
		chord := p1.Dist(p2)
		ab := math.Abs(b)
		big := math.Max(math.Max(math.Abs(x1), math.Abs(y1)), math.Max(math.Abs(x2), math.Abs(y2)))
		if !(chord > 1e-3 && chord < 1e6 && big < 1e6 && ab > 1e-2 && ab < 1e2) {
			return
		}
		tol := 1e-6 * (r + big)
		if d := c.Dist(p1); math.Abs(d-r) > tol {
			t.Fatalf("|c-p1| = %v, r = %v", d, r)
		}
		if d := c.Dist(p2); math.Abs(d-r) > tol {
			t.Fatalf("|c-p2| = %v, r = %v", d, r)
		}
		sweep := math.Mod(a2-a1+720, 360)
		want := 4 * math.Atan(ab) * 180 / math.Pi
		if d := math.Abs(sweep - want); d > 1e-4 && math.Abs(d-360) > 1e-4 {
			t.Fatalf("sweep %v, want %v", sweep, want)
		}
	})
}

// FuzzNearestLineweight checks that the result is a standard, non-zero
// lineweight and the nearest one for moderate widths.
func FuzzNearestLineweight(f *testing.F) {
	for _, v := range []float64{0, 0.25, 0.52, 5, -1, 1e-300, math.NaN()} {
		f.Add(v)
	}
	ws := Lineweights()
	f.Fuzz(func(t *testing.T, mm float64) {
		got := NearestLineweight(mm)
		if got == 0 || !slices.Contains(ws, got) {
			t.Fatalf("NearestLineweight(%v) = %d, not a non-zero standard weight", mm, got)
		}
		if !(mm >= 0 && mm < 1e3) {
			return
		}
		h := mm * 100
		for _, w := range ws[1:] {
			// Ties round up, and mm*100 carries float error, so allow 1e-9.
			if math.Abs(float64(w)-h) < math.Abs(float64(got)-h)-1e-9 {
				t.Fatalf("NearestLineweight(%v) = %d, %d is nearer", mm, got, w)
			}
		}
	})
}

// FuzzColor checks the ranges and round trips of the colour helpers.
func FuzzColor(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(0), 255, 0)
	f.Add(uint8(255), uint8(128), uint8(0), 30, -5)
	f.Fuzz(func(t *testing.T, r, g, b uint8, i, thr int) {
		c := Color{r, g, b}
		if n := NearestACI(c); n < 1 || n > 255 {
			t.Fatalf("NearestACI(%v) = %d", c, n)
		}
		if n := BaseACI(c); n < 1 || n > 9 {
			t.Fatalf("BaseACI(%v) = %d", c, n)
		}
		if ColorOf(c) != c {
			t.Fatalf("ColorOf(%v) = %v", c, ColorOf(c))
		}
		if (i < 0 || i > 255) && ACIColor(i) != (Color{}) {
			t.Fatalf("ACIColor(%d) = %v, want black", i, ACIColor(i))
		}
		_ = IsBlackOrWhite(c, thr)
	})
}
