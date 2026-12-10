package vectorize

import (
	"fmt"
	"math"
	"testing"
)

// Shape accuracy on clean synthetic ink (radtrace's Photo to DWG checks,
// issues #83 and #84). Positions are offset from the pixel grid so no
// case lines up with it exactly.

// Issue #84: a 3 px stroke was measured as 4 (and as 6 on a 30° line):
// the measure was the commonest horizontal or vertical run, which is
// longer than the stroke on any slanted line.
func TestTraceStrokeWidth(t *testing.T) {
	for _, w := range []float64{2, 3, 4, 5, 6} {
		for _, deg := range []float64{0, 10, 30, 45, 60, 90} {
			a, b := lineEnds(deg)
			g := blank(300, 300)
			inkSeg(g, a, b, w)
			res, err := Trace(g, nil)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(res.StrokeWidth-w) > 0.5 {
				t.Errorf("w %g at %g°: StrokeWidth %.2f", w, deg, res.StrokeWidth)
			}
		}
	}
	// a drawing with several directions and curves
	for _, w := range []float64{3, 4} {
		g := blank(300, 300)
		for _, deg := range []float64{0, 30, 75, 120} {
			a, b := lineEnds(deg)
			inkSeg(g, a, b, w)
		}
		inkArc(g, Point{150.3, 150.55}, 60, 0.3, 2, w)
		inkArc(g, Point{150.3, 150.55}, 120, -2, 0, w)
		res, err := Trace(g, nil)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(res.StrokeWidth-w) > 0.5 {
			t.Errorf("w %g, mixed drawing: StrokeWidth %.2f", w, res.StrokeWidth)
		}
	}
}

func lineEnds(deg float64) (a, b Point) {
	th := deg * math.Pi / 180
	c, s := 100*math.Cos(th), 100*math.Sin(th)
	return Point{150.3 - c, 150.55 - s}, Point{150.3 + c, 150.55 + s}
}

// Issue #84: line ends came out trimmed by about half a stroke on
// horizontal and vertical lines and by up to three strokes on
// diagonals; a 45° line 3 px wide traced to nothing at all.
func TestTraceLineEnds(t *testing.T) {
	for _, w := range []float64{2, 3, 4, 5, 6} {
		for _, deg := range []float64{0, 10, 30, 45, 60, 90, 135, 160} {
			a, b := lineEnds(deg)
			g := blank(300, 300)
			inkSeg(g, a, b, w)
			res, err := Trace(g, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Shapes) != 1 || res.Shapes[0].Kind != Line {
				t.Errorf("w %g at %g°: want one line, got %s", w, deg, describe(res.Shapes))
				continue
			}
			s := res.Shapes[0]
			e0 := math.Min(dist(s.P0, a), dist(s.P0, b))
			e1 := math.Min(dist(s.P1, a), dist(s.P1, b))
			if e0 > w/2 || e1 > w/2 {
				t.Errorf("w %g at %g°: ends %.1f and %.1f px from the drawn ends", w, deg, e0, e1)
			}
		}
	}
}

// Issue #83: isolated arcs came out as chains of lines, or as arcs with
// the radius about 10% low and the centre several pixels off. Thinning
// left diagonal runs as staircases whose every step was a junction, so
// the centre line was cut into pieces too short to fit an arc.
func TestTraceIsolatedArcs(t *testing.T) {
	for _, w := range []float64{3, 4} {
		for _, r := range []float64{25, 50, 75, 100} {
			for _, a0 := range []float64{0, 30, 100, 200, 290} {
				for _, sweep := range []float64{90, 200} {
					c := Point{150.3, 150.55}
					st, en := a0*math.Pi/180, (a0+sweep)*math.Pi/180
					g := blank(300, 300)
					inkArc(g, c, r, st, en, w)
					res, err := Trace(g, nil)
					if err != nil {
						t.Fatal(err)
					}
					name := fmt.Sprintf("w %g r %g from %g° sweep %g°", w, r, a0, sweep)
					if len(res.Shapes) != 1 || res.Shapes[0].Kind != Arc {
						t.Errorf("%s: want one arc, got %s", name, describe(res.Shapes))
						continue
					}
					s := res.Shapes[0]
					if math.Abs(s.Radius-r) > w/2 || dist(s.Center, c) > w {
						t.Errorf("%s: radius %.1f, centre %.1f px off", name, s.Radius, dist(s.Center, c))
					}
					p0 := Point{c.X + r*math.Cos(st), c.Y + r*math.Sin(st)}
					p1 := Point{c.X + r*math.Cos(en), c.Y + r*math.Sin(en)}
					e0 := math.Min(dist(s.P0, p0), dist(s.P0, p1))
					e1 := math.Min(dist(s.P1, p0), dist(s.P1, p1))
					if e0 > w || e1 > w {
						t.Errorf("%s: ends %.1f and %.1f px from the drawn ends", name, e0, e1)
					}
					if s.Start < -math.Pi || s.Start >= math.Pi || s.End <= s.Start {
						t.Errorf("%s: angles %g to %g", name, s.Start, s.End)
					}
				}
			}
		}
	}
}

func describe(sh []Shape) string {
	s := fmt.Sprintf("%d shapes:", len(sh))
	for _, x := range sh {
		switch x.Kind {
		case Line:
			s += fmt.Sprintf(" line (%.1f,%.1f)-(%.1f,%.1f)", x.P0.X, x.P0.Y, x.P1.X, x.P1.Y)
		default:
			s += fmt.Sprintf(" %v c (%.1f,%.1f) r %.1f", x.Kind, x.Center.X, x.Center.Y, x.Radius)
		}
	}
	return s
}
