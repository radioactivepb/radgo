package geom

import (
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestRingBasics(t *testing.T) {
	sq := Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}}
	if sq.Area() != 100 || sq.Reverse().Area() != -100 {
		t.Errorf("Area %v", sq.Area())
	}
	if c, ok := sq.Centroid(); !ok || c != Pt(5, 5) {
		t.Errorf("Centroid %v", c)
	}
	if sq.Perimeter() != 40 {
		t.Error("Perimeter")
	}
	if sq.Orientation() != CounterClockwise || sq.Reverse().Orientation() != Clockwise {
		t.Error("Orientation")
	}
	for p, want := range map[Point]Location{{5, 5}: Inside, {10, 5}: Boundary, {0, 0}: Boundary, {11, 5}: Outside, {5, 10.0000001}: Outside} {
		if got := sq.Locate(p); got != want {
			t.Errorf("Locate(%v) = %v, want %v", p, got, want)
		}
	}
	// Far from the origin the relative-to-first-vertex sum stays exact.
	far := sq.Transform(Translate(1e9, -1e9))
	if far.Area() != 100 {
		t.Errorf("far Area %v", far.Area())
	}
	if c, _ := far.Centroid(); c.Dist(Pt(1e9+5, -1e9+5)) > 1e-6 {
		t.Errorf("far Centroid %v", c)
	}
	// Degenerate rings.
	line := Ring{{0, 0}, {4, 0}}
	if c, ok := line.Centroid(); !ok || c != Pt(2, 0) {
		t.Errorf("line centroid %v", c)
	}
	if _, ok := Ring(nil).Centroid(); ok {
		t.Error("empty centroid ok")
	}
	if (Ring{{0, 0}, {1, 1}, {2, 2}}).Orientation() != Collinear {
		t.Error("collinear ring orientation")
	}
	if (Ring{{0, 0}, {math.NaN(), 1}, {2, 0}}).Locate(Pt(1, 0.1)) != Outside {
		t.Error("NaN ring locate")
	}
}

// geomRayCast is a simple, independent even-odd test used as an oracle
// on grid polygons, where all arithmetic is exact.
func geomRayCast(r Ring, p Point) (inside, on bool) {
	for i := range r {
		a, b := r[i], r[(i+1)%len(r)]
		if (a.X-p.X)*(b.Y-p.Y) == (b.X-p.X)*(a.Y-p.Y) &&
			math.Min(a.X, b.X) <= p.X && p.X <= math.Max(a.X, b.X) &&
			math.Min(a.Y, b.Y) <= p.Y && p.Y <= math.Max(a.Y, b.Y) {
			return false, true
		}
		if (a.Y > p.Y) != (b.Y > p.Y) {
			x := a.X + (p.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y)
			if p.X < x {
				inside = !inside
			}
		}
	}
	return inside, false
}

func TestWindingAgainstRayCast(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for range geomN(2000) {
		// A star-shaped (simple) polygon on the integer grid around (50, 50).
		n := 3 + r.IntN(12)
		ring := make(Ring, n)
		for i := range ring {
			th := 2 * math.Pi * (float64(i) + r.Float64()*0.8) / float64(n)
			rad := 5 + r.Float64()*40
			ring[i] = Pt(math.Round(50+rad*math.Cos(th)), math.Round(50+rad*math.Sin(th)))
		}
		for range 20 {
			p := Pt(float64(r.IntN(101)), float64(r.IntN(101)))
			in, on := geomRayCast(ring, p)
			w, onEdge := ring.Winding(p)
			if on != onEdge {
				t.Fatalf("ring %v p %v: onEdge %v, ray cast %v", ring, p, onEdge, on)
			}
			if !on && (w != 0) != in && (w%2 != 0) != in {
				t.Fatalf("ring %v p %v: winding %d, ray cast inside %v", ring, p, w, in)
			}
		}
	}
}

func TestLocateRingsRules(t *testing.T) {
	outer := Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}}
	inner := Ring{{2, 2}, {8, 2}, {8, 8}, {2, 8}}
	p := Pt(5, 5) // winding 2 with both CCW
	rings := []Ring{outer, inner}
	want := map[FillRule]Location{NonZero: Inside, EvenOdd: Outside, Positive: Inside, Negative: Outside, FillRule(9): Outside}
	for rule, w := range want {
		if got := LocateRings(p, rings, rule); got != w {
			t.Errorf("%v: %v, want %v", rule, got, w)
		}
	}
	if LocateRings(Pt(2, 5), rings, EvenOdd) != Boundary {
		t.Error("boundary")
	}
	if FillRule(9).String() != "FillRule(9)" || EvenOdd.String() != "evenodd" {
		t.Error("FillRule.String")
	}
}

func TestPolygon(t *testing.T) {
	p := Polygon{
		Outer: Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}},
		Holes: []Ring{{{2, 2}, {2, 4}, {4, 4}, {4, 2}}},
	}
	if p.Area() != 96 {
		t.Errorf("Area %v", p.Area())
	}
	c, ok := p.Centroid()
	want := Pt((100*5-4*3)/96.0, (100*5-4*3)/96.0)
	if !ok || c.Dist(want) > 1e-12 {
		t.Errorf("Centroid %v, want %v", c, want)
	}
	for q, want := range map[Point]Location{{3, 3}: Outside, {2, 3}: Boundary, {6, 6}: Inside, {-1, 0}: Outside} {
		if got := p.Locate(q); got != want {
			t.Errorf("Locate(%v) = %v want %v", q, got, want)
		}
	}
	m := p.Transform(Scale(-1, 1))
	if m.Outer.Area() <= 0 || m.Holes[0].Area() >= 0 {
		t.Error("mirror kept orientation wrong")
	}
	n := Polygon{Outer: Ring{{0, 0}, {0, 0}, {0, 5}, {5, 5}, {5, 0}, {0, 0}}, Holes: []Ring{{{1, 1}, {2, 2}, {3, 3}}, {{1, 1}, {2, 1}, {2, 2}}}}.Normalize()
	if len(n.Outer) != 4 || n.Outer.Area() != 25 || len(n.Holes) != 1 || n.Holes[0].Area() >= 0 {
		t.Errorf("Normalize = %+v", n)
	}
	mp := MultiPolygon{p, {Outer: Ring{{20, 0}, {21, 0}, {21, 1}, {20, 1}}}}
	if mp.Area() != 97 || mp.Bounds() != (Rect{Pt(0, 0), Pt(21, 10)}) || len(mp.Rings()) != 3 {
		t.Error("MultiPolygon")
	}
	if mp.Locate(Pt(20.5, 0.5)) != Inside || mp.Locate(Pt(15, 5)) != Outside {
		t.Error("MultiPolygon.Locate")
	}
	if LocateRings(Pt(3, 3), mp.Rings(), NonZero) != Outside {
		t.Error("Rings under NonZero")
	}
}

func TestPolyline(t *testing.T) {
	pl := Polyline{{0, 0}, {3, 4}, {3, 10}}
	if pl.Len() != 11 {
		t.Error("Len")
	}
	q, i, tt := pl.Closest(Pt(5, 7))
	if q != Pt(3, 7) || i != 1 || tt != 0.5 {
		t.Errorf("Closest %v %d %v", q, i, tt)
	}
	if _, i, _ := Polyline(nil).Closest(Pt(1, 1)); i != -1 {
		t.Error("empty Closest")
	}
	if !slices.Equal(pl.Reverse(), Polyline{{3, 10}, {3, 4}, {0, 0}}) {
		t.Error("Reverse")
	}
	if pl.Bounds() != (Rect{Pt(0, 0), Pt(3, 10)}) {
		t.Error("Bounds")
	}
}

func TestConvexHull(t *testing.T) {
	h := ConvexHull([]Point{{0, 0}, {10, 0}, {5, 5}, {10, 10}, {0, 10}, {5, 0}, {0, 0}, {math.NaN(), 1}})
	if !slices.Equal(h, Ring{{0, 0}, {10, 0}, {10, 10}, {0, 10}}) {
		t.Errorf("hull %v", h)
	}
	if ConvexHull(nil) != nil || len(ConvexHull([]Point{{1, 1}, {1, 1}})) != 1 {
		t.Error("tiny hulls")
	}
	if h := ConvexHull([]Point{{0, 0}, {1, 1}, {2, 2}, {3, 3}}); len(h) != 2 {
		t.Errorf("collinear hull %v", h)
	}
	r := rand.New(rand.NewPCG(9, 10))
	for range geomN(500) {
		pts := make([]Point, 3+r.IntN(200))
		for i := range pts {
			pts[i] = Pt(math.Round(r.NormFloat64()*100), math.Round(r.NormFloat64()*100))
		}
		h := ConvexHull(pts)
		if len(h) < 3 {
			continue
		}
		for i := range h {
			if o := Orient(h[i], h[(i+1)%len(h)], h[(i+2)%len(h)]); o != CounterClockwise {
				t.Fatalf("hull not strictly convex CCW at %d: %v", i, h)
			}
			if h[i].Y < h[0].Y || (h[i].Y == h[0].Y && h[i].X < h[0].X) {
				t.Fatal("hull does not start at lowest-leftmost point")
			}
		}
		for _, p := range pts {
			if h.Locate(p) == Outside {
				t.Fatalf("point %v outside hull", p)
			}
		}
	}
}

func TestSimplifyDP(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for range geomN(300) {
		n := 2 + r.IntN(300)
		pts := make([]Point, n)
		for i := range pts {
			pts[i] = Pt(float64(i), math.Sin(float64(i)/10)*20+r.NormFloat64())
		}
		tol := r.Float64() * 3
		out, err := SimplifyDP(pts, tol, nil)
		if err != nil {
			t.Fatal(err)
		}
		if out[0] != pts[0] || out[len(out)-1] != pts[n-1] {
			t.Fatal("ends not kept")
		}
		// Every dropped point is within tol of the kept segment spanning it.
		j := 0
		for k := 1; k < len(out); k++ {
			seg := Segment{out[k-1], out[k]}
			for pts[j] != out[k-1] {
				j++
			}
			for j < n && pts[j] != out[k] {
				if seg.Dist(pts[j]) > tol {
					t.Fatalf("point %d at %v from kept chain, tol %v", j, seg.Dist(pts[j]), tol)
				}
				j++
			}
		}
	}
	// Ring: a noisy circle keeps at least 3 points.
	var ring []Point
	for i := range 100 {
		th := float64(i) / 100 * 2 * math.Pi
		ring = append(ring, Pt(10*math.Cos(th), 10*math.Sin(th)))
	}
	out, err := SimplifyDP(ring, 100, &SimplifyOptions{Closed: true})
	if err != nil || len(out) != 3 {
		t.Errorf("closed DP with huge tol: %d points, %v", len(out), err)
	}
	out, _ = SimplifyDP(ring, 0.05, &SimplifyOptions{Closed: true})
	if len(out) < 8 || len(out) > 60 {
		t.Errorf("closed DP kept %d points", len(out))
	}
}

func TestSimplifyVW(t *testing.T) {
	pts := []Point{{0, 0}, {1, 0.01}, {2, 0}, {3, 5}, {4, 0}}
	out, err := SimplifyVW(pts, 0.1, nil)
	if err != nil || !slices.Equal(out, []Point{{0, 0}, {3, 5}, {4, 0}}) && !slices.Equal(out, []Point{{0, 0}, {2, 0}, {3, 5}, {4, 0}}) {
		t.Errorf("VW %v %v", out, err)
	}
	out, _ = SimplifyVW([]Point{{0, 0}, {1, 0}, {2, 0}, {2, 1}, {0, 1}}, 1e9, &SimplifyOptions{Closed: true})
	if len(out) != 3 {
		t.Errorf("closed VW kept %d", len(out))
	}
}

func TestSimplifyErrors(t *testing.T) {
	pts := []Point{{0, 0}, {1, math.Inf(1)}, {2, 0}}
	_, err := SimplifyDP(pts, 1, nil)
	var ie *InputError
	if !errors.Is(err, ErrNonFinite) || !errors.As(err, &ie) || ie.Vertex != 1 || ie.Op != "SimplifyDP" {
		t.Errorf("non-finite: %v", err)
	}
	if ie != nil && ie.Error() != "geom: SimplifyDP: ring -1 vertex 1: geom: value is NaN or infinite" {
		t.Errorf("message %q", ie.Error())
	}
	if _, err := SimplifyVW([]Point{{0, 0}}, -1, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative: %v", err)
	}
	if _, err := SimplifyDP([]Point{{0, 0}}, math.NaN(), nil); !errors.Is(err, ErrNonFinite) {
		t.Errorf("NaN tol: %v", err)
	}
	big := make([]Point, 11)
	if _, err := SimplifyDP(big, 1, &SimplifyOptions{Limits: Limits{MaxVertices: 10}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxVertices: %v", err)
	}
	// A zig-zag that DP splits one point at a time is quadratic.
	zz := make([]Point, 2000)
	for i := range zz {
		zz[i] = Pt(float64(i), float64(i*i))
	}
	if _, err := SimplifyDP(zz, 0, &SimplifyOptions{Limits: Limits{MaxWork: 10000}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxWork: %v", err)
	}
	if _, err := SimplifyVW(zz, 1e30, &SimplifyOptions{Limits: Limits{MaxWork: 100}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("VW MaxWork: %v", err)
	}
}
