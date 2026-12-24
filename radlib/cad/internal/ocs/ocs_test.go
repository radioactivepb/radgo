package ocs

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

var extrusions = [][3]float64{{0, 0, 1}, {0, 0, 7}, {0, 0, -1}, {1e-16, 0, -1}, {0.3, -0.4, 0.5}, {0.3, 0.4, -0.5}, {0.01, 0.01, 1}, {0.01, 0, -1}, {1e300, 1e300, 1e300}}

func near(a, b drawing.Point) bool { return math.Hypot(a.X-b.X, a.Y-b.Y) < 1e-6 }

// at returns the point of an arc, circle or ellipse a share k of the way along.
func at(e drawing.Entity, k float64) drawing.Point {
	c, u, ratio, t := drawing.Point{}, drawing.Point{}, 1.0, 0.0
	switch e := e.(type) {
	case *drawing.Circle:
		c, u, t = e.Center, drawing.Point{X: e.Radius}, 2*math.Pi*k
	case *drawing.Arc:
		sw := math.Mod(e.EndAngle-e.StartAngle+720, 360)
		c, u, t = e.Center, drawing.Point{X: e.Radius}, (e.StartAngle+k*sw)*math.Pi/180
	case *drawing.Ellipse:
		sw := math.Mod(e.EndParam-e.StartParam+4*math.Pi, 2*math.Pi)
		if e.EndParam-e.StartParam >= 2*math.Pi {
			sw = 2 * math.Pi
		}
		c, u, ratio, t = e.Center, e.MajorAxis, e.Ratio, e.StartParam+k*sw
	}
	s, co := math.Sincos(t)
	return drawing.Point{X: c.X + u.X*co - ratio*u.Y*s, Y: c.Y + u.Y*co + ratio*u.X*s}
}

// The projected curve has the projected points of the arc in space, from one
// end to the other or back.
func TestCircle(t *testing.T) {
	for _, n := range extrusions {
		s, ok := New(n)
		if !ok {
			t.Fatal(n)
		}
		for _, span := range [][2]float64{{0, 360}, {30, 200}, {300, 20}} {
			full := span[1]-span[0] == 360
			e := s.Circle(drawing.Style{Layer: "L"}, 3, -2, 5, 1.5, full, span[0], span[1])
			if e.EntityStyle().Layer != "L" {
				t.Errorf("%v: no style", n)
			}
			sweep := math.Mod(span[1]-span[0]+720, 360)
			for i := range 9 {
				k := float64(i) / 8
				sin, cos := math.Sincos((span[0] + k*sweep) * math.Pi / 180)
				p := s.Point(3+1.5*cos, -2+1.5*sin, 5)
				if full {
					// Any point will do: its distance from the curve.
					best := math.Inf(1)
					for j := range 200000 {
						q := at(e, float64(j)/200000)
						best = math.Min(best, math.Hypot(p.X-q.X, p.Y-q.Y))
					}
					if best > 1e-4 {
						t.Errorf("%v: %v is %v from the curve", n, p, best)
					}
				} else if !near(p, at(e, k)) && !near(p, at(e, 1-k)) {
					t.Errorf("%v, %v: %v at %v, not on %+v", n, span, p, k, e)
				}
			}
		}
	}
}

func TestEllipse(t *testing.T) {
	for _, n := range extrusions {
		s, _ := New(n)
		// A major axis in the plane.
		m := [3]float64{2*s.ax[0] + s.ay[0], 2*s.ax[1] + s.ay[1], 2*s.ax[2] + s.ay[2]}
		minor := cross3(s.n, m)
		e := s.Ellipse(drawing.Style{}, drawing.Point{X: 3, Y: 4}, m, 0.4, 1, 3)
		for i := range 9 {
			k := float64(i) / 8
			sin, cos := math.Sincos(1 + 2*k)
			p := drawing.Point{X: 3 + m[0]*cos + 0.4*minor[0]*sin, Y: 4 + m[1]*cos + 0.4*minor[1]*sin}
			if !near(p, at(e, k)) && !near(p, at(e, 1-k)) {
				t.Errorf("%v: %v at %v, not on %+v", n, p, k, e)
			}
		}
	}
}

func TestPoint(t *testing.T) {
	for _, c := range []struct{ n, p, want [3]float64 }{
		{[3]float64{0, 0, 1}, [3]float64{1, 2, 3}, [3]float64{1, 2}},
		{[3]float64{0, 0, -1}, [3]float64{1, 2, 3}, [3]float64{-1, 2}},
		{[3]float64{1, 0, 0}, [3]float64{1, 2, 3}, [3]float64{3, 1}}, // X is +Wy, Y is +Wz
		{[3]float64{0, -2, 0}, [3]float64{1, 2, 3}, [3]float64{1, -3}},
	} {
		s, ok := New(c.n)
		if got := s.Point(c.p[0], c.p[1], c.p[2]); !ok || !near(got, drawing.Point{X: c.want[0], Y: c.want[1]}) {
			t.Errorf("%v of %v: %v, want %v", c.p, c.n, got, c.want)
		}
	}
}

func TestVertices(t *testing.T) {
	line := func(bulge float64) []drawing.Vertex {
		return []drawing.Vertex{{P: drawing.Point{X: 1}, Bulge: bulge}, {P: drawing.Point{X: 2, Y: 1}}}
	}
	s, _ := New([3]float64{0, 0, -1})
	if v := line(0.5); !s.Vertices(v, 9) || v[0].Bulge != -0.5 || !near(v[1].P, drawing.Point{X: -2, Y: 1}) {
		t.Errorf("mirrored: %v", v)
	}
	s, _ = New([3]float64{1, 1, 1})
	if v := line(0.5); s.Vertices(v, 9) || v[0] != line(0.5)[0] || v[1] != line(0.5)[1] {
		t.Errorf("tilted, with a bulge: %v", v)
	}
	if v := line(0); !s.Vertices(v, 9) || !near(v[1].P, s.Point(2, 1, 9)) {
		t.Errorf("tilted: %v", v)
	}
}

func TestText(t *testing.T) {
	a, b := drawing.Point{X: 1, Y: 2}, drawing.Point{X: 5, Y: 2}
	ma, mb := drawing.Point{X: -1, Y: 2}, drawing.Point{X: -5, Y: 2}
	s, _ := New([3]float64{0, 0, -1})
	for _, c := range []struct {
		h             drawing.HAlign
		v             drawing.VAlign
		insert, align drawing.Point
		want          drawing.HAlign
	}{
		{drawing.AlignLeft, 0, ma, ma, drawing.AlignRight},
		{drawing.AlignLeft, 1, ma, mb, drawing.AlignRight},
		{drawing.AlignRight, 0, mb, mb, drawing.AlignLeft},
		{drawing.AlignCenter, 0, ma, mb, drawing.AlignCenter},
		{drawing.AlignFit, 0, mb, ma, drawing.AlignFit},
	} {
		x := &drawing.Text{Insert: a, Align: b, Rotation: 30, HAlign: c.h, VAlign: c.v}
		if !s.Text(x, 3, 3) || x.Rotation != -30 || x.HAlign != c.want || x.VAlign != c.v || !near(x.Insert, c.insert) || !near(x.Align, c.align) {
			t.Errorf("%d, %d: %+v", c.h, c.v, x)
		}
	}
	s, _ = New([3]float64{1, 0, 1})
	if x := (&drawing.Text{Insert: a}); s.Text(x, 3, 3) || x.Insert != a {
		t.Errorf("tilted: %+v", x)
	}
}

func TestNoPlane(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	for _, n := range [][3]float64{{}, {nan, 0, 1}, {0, 0, nan}, {inf, 0, 0}, {0, 0, -inf}, {inf, nan, 0}} {
		if _, ok := New(n); ok {
			t.Errorf("%v is one", n)
		}
	}
	for _, n := range [][3]float64{{5e-324, 0, 0}, {math.MaxFloat64, math.MaxFloat64, 0}} {
		s, ok := New(n)
		if !ok {
			t.Fatalf("%v is none", n)
		}
		if e := s.Circle(drawing.Style{}, 0, 0, 0, 1, true, 0, 0); e != nil {
			t.Errorf("edge on: %+v", e)
		}
	}
}
