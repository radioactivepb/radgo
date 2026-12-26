package cleanup

import (
	"fmt"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// TestArcsHairpin: a long line that turns back beside itself has all its
// vertices near two points, which any circle as wide as the line is long
// passes through. It used to become that circle.
func TestArcsHairpin(t *testing.T) {
	opts := map[string]*ArcOptions{
		"default": nil,
		"scan":    {MaxTurn: 0.9, MaxDeviationPct: 6, MinSegments: 4, Tolerance: 0.02, AbsDeviation: 0.01},
	}
	for name, o := range opts {
		for _, r := range []float64{0.001, 0.004, 0.02, 0.1} {
			for _, steps := range []int{4, 6, 8, 12} {
				for _, back := range []float64{10, 9, 5} {
					t.Run(fmt.Sprintf("%s/r%g/%d/%g", name, r, steps, back), func(t *testing.T) {
						pts := []drawing.Point{{X: -5, Y: 5 - r}}
						for i := 0; i <= steps; i++ {
							s, c := math.Sincos(-math.Pi/2 + math.Pi*float64(i)/float64(steps))
							pts = append(pts, drawing.Point{X: 5 + r*c, Y: 5 + r*s})
						}
						pts = append(pts, drawing.Point{X: 5 - back, Y: 5 + r})
						for _, p := range ArcsFromSegments(pts, drawing.Style{}, o) {
							if p.Kind == KindArc && p.Radius > 2*r+0.05 {
								t.Errorf("arc of radius %g, sweep %g", p.Radius, p.Sweep)
							}
						}
					})
				}
			}
		}
	}
}

// TestArcsLineWithBend: the same with a bend of less than a half turn: a
// line that ends in a tiny quarter turn is no wide arc.
func TestArcsLineWithBend(t *testing.T) {
	for _, turn := range []float64{1, math.Pi / 2, 2.5} {
		for _, r := range []float64{0.004, 0.02} {
			pts := []drawing.Point{{X: -5, Y: 5 - r}}
			for i := 0; i <= 8; i++ {
				s, c := math.Sincos(-math.Pi/2 + turn*float64(i)/8)
				pts = append(pts, drawing.Point{X: 5 + r*c, Y: 5 + r*s})
			}
			for _, o := range []*ArcOptions{nil, {MaxTurn: 0.9, MaxDeviationPct: 6, Tolerance: 0.02, AbsDeviation: 0.01}} {
				got := ArcsFromSegments(pts, drawing.Style{}, o)
				if len(got) == 0 || got[0].Kind != KindLine || got[0].P1 != pts[1] {
					t.Errorf("turn %g, radius %g, %+v: %+v", turn, r, o, got)
				}
			}
		}
	}
}

// TestArcsCoarseCircles: circles of few sides, whose sides are much
// shorter than the arcs they stand for, are still circles.
func TestArcsCoarseCircles(t *testing.T) {
	for _, n := range []int{3, 4, 5, 6, 8, 12, 40} {
		var pts []drawing.Point
		for i := 0; i <= n; i++ {
			s, c := math.Sincos(2 * math.Pi * float64(i%n) / float64(n))
			pts = append(pts, drawing.Point{X: 3 * c, Y: 3 * s})
		}
		o := &ArcOptions{MaxTurn: 2*math.Pi/float64(n) + 0.01, MinSegments: 3, AbsDeviation: 0.01}
		got := ArcsFromSegments(pts, drawing.Style{}, o)
		if len(got) != 1 || !got[0].IsFullCircle() || math.Abs(got[0].Radius-3) > 0.05 {
			t.Errorf("%d sides: %+v", n, got)
		}
	}
}
