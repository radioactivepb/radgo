package cleanup

import (
	"math"
	"testing"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
)

func ringCircle(cx, cy, r float64, n int, cw bool) []drawing.Point {
	pts := make([]drawing.Point, n)
	for i := range pts {
		a := 2 * math.Pi * float64(i) / float64(n)
		if cw {
			a = -a
		}
		pts[i] = drawing.Point{X: cx + r*math.Cos(a), Y: cy + r*math.Sin(a)}
	}
	return pts
}

// ringDist is the distance from p to the boundary of the closed ring.
func ringDist(p drawing.Point, ring []drawing.Point) float64 {
	d := math.Inf(1)
	for i := range ring {
		d = min(d, segDist(p, ring[i], ring[(i+1)%len(ring)]))
	}
	return d
}

// Issue #81: collinear-vertex removal tested every vertex against its
// original neighbours at once, so a finely drawn loop lost every vertex
// and vanished while ok stayed true.
func TestUnionRingsFineLoops(t *testing.T) {
	const eps = 0.02
	for _, c := range []struct {
		r float64
		n int
	}{{5, 96}, {2, 48}, {5, 48}, {5, 2000}, {0.5, 400}} {
		in := ringCircle(1, 2, c.r, c.n, false)
		loops, ok := UnionRings([][]drawing.Point{in}, eps)
		if !ok || len(loops) != 1 {
			t.Errorf("r %g n %d: ok %v, %d loops, want 1", c.r, c.n, ok, len(loops))
			continue
		}
		l := loops[0]
		if len(l) < 3 || len(l) > c.n {
			t.Errorf("r %g n %d: %d vertices", c.r, c.n, len(l))
		}
		// Simplification stays within eps of the drawn outline.
		for _, p := range in {
			if d := ringDist(p, l); d > eps*(1+1e-9) {
				t.Errorf("r %g n %d: input vertex %v is %g from the loop", c.r, c.n, p, d)
				break
			}
		}
		want, got := ringArea(in), ringArea(l)
		if got <= 0 || math.Abs(got-want) > eps*2*math.Pi*c.r {
			t.Errorf("r %g n %d: area %g, want %g", c.r, c.n, got, want)
		}
	}
}

// Collinear vertices are still removed, including the first one, and a
// loop that is flat within eps is dropped, never returned with fewer than
// three vertices.
func TestUnionRingsCollinear(t *testing.T) {
	sq := []drawing.Point{{X: 1, Y: 0}, {X: 2, Y: 0}, {X: 2, Y: 1}, {X: 2, Y: 2}, {X: 1, Y: 2}, {X: 0, Y: 2}, {X: 0, Y: 1}, {X: 0, Y: 0}}
	loops, ok := UnionRings([][]drawing.Point{sq}, 1e-6)
	if !ok || len(loops) != 1 || len(loops[0]) != 4 {
		t.Fatalf("ok %v loops %v", ok, loops)
	}
	flat := []drawing.Point{{X: 0, Y: 0}, {X: 5, Y: 0.001}, {X: 10, Y: 0}, {X: 5, Y: -0.001}}
	loops, ok = UnionRings([][]drawing.Point{flat}, 0.01)
	if !ok || len(loops) != 0 {
		t.Fatalf("flat: ok %v loops %v", ok, loops)
	}
}

// Outer boundaries run counter-clockwise and holes clockwise, whether a
// hole comes from tiles around it or from a ring inside another ring (an
// outline and its hole, as an even-odd fill is drawn).
func TestUnionRingsHoleOrientation(t *testing.T) {
	rect := func(x0, y0, x1, y1 float64) []drawing.Point {
		return []drawing.Point{{X: x0, Y: y0}, {X: x1, Y: y0}, {X: x1, Y: y1}, {X: x0, Y: y1}}
	}
	tiles := [][]drawing.Point{rect(0, 0, 3, 1), rect(0, 2, 3, 3), rect(0, 1, 1, 2), rect(2, 1, 3, 2)}
	annulus := [][]drawing.Point{ringCircle(0, 0, 5, 96, false), ringCircle(0, 0, 2, 48, false)}
	annulusCW := [][]drawing.Point{ringCircle(0, 0, 5, 96, true), ringCircle(0, 0, 2, 48, true)}
	for name, rings := range map[string][][]drawing.Point{"tiles": tiles, "annulus": annulus, "annulus cw": annulusCW} {
		loops, ok := UnionRings(rings, 0.02)
		if !ok || len(loops) != 2 {
			t.Errorf("%s: ok %v, %d loops", name, ok, len(loops))
			continue
		}
		a0, a1 := ringArea(loops[0]), ringArea(loops[1])
		if math.Abs(a0) < math.Abs(a1) {
			a0, a1 = a1, a0
		}
		if a0 <= 0 || a1 >= 0 {
			t.Errorf("%s: outer area %g, hole area %g; want outer > 0, hole < 0", name, a0, a1)
		}
	}
}
