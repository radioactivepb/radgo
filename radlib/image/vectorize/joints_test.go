package vectorize

import (
	"math"
	"testing"
)

// Small strokes with corners cut off, as in lettering: the short lines at the
// corners and between them must neither shrink to a point nor turn up at the
// image's edge, where mergeCollinear put two such points.
func TestTraceShortStrokes(t *testing.T) {
	for _, sw := range []float64{4, 5, 6} {
		for wide := 3.4 * sw; wide <= 6*sw; wide += 1.3 {
			for _, turned := range []bool{false, true} {
				cut := 0.8 * sw
				path := []Point{{40, 60}, {40, 100}, {40 + cut, 100 + cut}, {40 + wide - cut, 100 + cut}, {40 + wide, 100}, {40 + wide, 60}}
				if turned {
					for i, p := range path {
						path[i] = Point{p.Y, p.X}
					}
				}
				g := blank(160, 160)
				for i := 1; i < len(path); i++ {
					inkSeg(g, path[i-1], path[i], sw)
				}
				res, err := Trace(g, &Options{StrokeWidth: sw})
				if err != nil {
					t.Fatal(err)
				}
				near := func(p Point) float64 {
					d := math.Inf(1)
					for _, s := range res.Shapes {
						if s.Kind == Line {
							d = min(d, segDist(p, s.P0, s.P1))
						} else if a := math.Mod(math.Atan2(p.Y-s.Center.Y, p.X-s.Center.X)-s.Start+4*math.Pi, 2*math.Pi); s.Kind == Circle || a <= s.End-s.Start {
							d = min(d, math.Abs(dist(p, s.Center)-s.Radius))
						}
					}
					return d
				}
				for i := 1; i < len(path); i++ {
					a, b := path[i-1], path[i]
					if m := (Point{(a.X + b.X) / 2, (a.Y + b.Y) / 2}); near(m) > sw/2 {
						t.Errorf("width %.0f, %.1f wide, turned %v: the stroke at %.0f is not drawn: %s", sw, wide, turned, m, describe(res.Shapes))
					}
				}
				for _, s := range res.Shapes {
					for _, p := range []Point{s.P0, s.P1} {
						if s.Kind != Circle && min(p.X, p.Y) < 35 {
							t.Errorf("width %.0f, %.1f wide, turned %v: %v at (%.1f, %.1f) where nothing is", sw, wide, turned, s.Kind, p.X, p.Y)
						}
					}
				}
			}
		}
	}
}

// The top of a small loop as thinning gives it: three short lines, of which
// each end is within reach of the next joint too.
func TestCleanupShortLines(t *testing.T) {
	line := func(x0, y0, x1, y1 float64) Shape {
		return Shape{Kind: Line, P0: Point{x0, y0}, P1: Point{x1, y1}}
	}
	side := Shape{Kind: Arc, Center: Point{12, 51}, Radius: 25, End: 0.8, P0: Point{37, 51}, P1: Point{29.4, 68.9}}
	got := cleanup([]Shape{side, line(37, 51, 34, 48), line(34, 48, 26, 48), line(26, 48, 23, 51), line(23, 51, 23, 75)}, nil, 4.9,
		Options{Tolerance: 4.9 / 3, SnapAngle: 2, MinLength: 7, MaxShapes: DefaultMaxShapes})
	top := false
	for _, s := range got {
		if s.Kind != Line {
			continue
		}
		if min(s.P0.Y, s.P1.Y) < 40 {
			t.Errorf("a line at the image's edge: %s", describe(got))
		}
		top = top || math.Abs(s.P0.Y-48) < 1 && math.Abs(s.P1.Y-48) < 1 && math.Abs(s.P0.X-s.P1.X) >= 8
	}
	if !top {
		t.Errorf("the top is not drawn: %s", describe(got))
	}
}

// A nick in a stroke bends its centre line there. The stroke is one line still.
func TestTraceNick(t *testing.T) {
	for _, turned := range []bool{false, true} {
		g := blank(400, 400)
		set := func(x, y int, v uint8) {
			if turned {
				x, y = y, x
			}
			g.Pix[y*g.Stride+x] = v
		}
		for x := 20; x < 380; x++ {
			for y := 100; y < 106; y++ {
				set(x, y, 0)
			}
		}
		for i, nick := range [][2]int{{204, 209}, {203, 206}, {202, 205}} {
			for x := nick[0]; x <= nick[1]; x++ {
				set(x, 100+i, 255)
			}
		}
		res, err := Trace(g, &Options{StrokeWidth: 4.9, SnapAngle: 0.25})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Shapes) != 1 || res.Shapes[0].Kind != Line || res.Shapes[0].Length() < 350 {
			t.Errorf("turned %v: want one line: %s", turned, describe(res.Shapes))
		}
	}
}
