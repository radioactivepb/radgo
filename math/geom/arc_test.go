package geom

import (
	"math"
	"math/rand/v2"
	"testing"
)

func geomRandArc(r *rand.Rand) Arc {
	a := Arc{
		Center:   geomRandPt(r, 100),
		Rx:       1 + r.Float64()*50,
		Ry:       1 + r.Float64()*50,
		Rotation: (r.Float64() - 0.5) * 8,
		Start:    (r.Float64() - 0.5) * 20,
		Sweep:    (r.Float64() - 0.5) * 4 * math.Pi,
	}
	if r.IntN(4) == 0 {
		a.Ry = a.Rx
	}
	return a
}

func TestArcBoundsFlattenCubics(t *testing.T) {
	r := rand.New(rand.NewPCG(23, 24))
	for range geomN(500) {
		a := geomRandArc(r)
		b := a.Bounds()
		sampled := EmptyRect
		for i := 0; i <= 4000; i++ {
			p := a.Eval(float64(i) / 4000)
			sampled = sampled.Extend(p)
			if !b.Inset(-1e-9).Contains(p) {
				t.Fatalf("%+v: point outside Bounds", a)
			}
		}
		if b.Min.Dist(sampled.Min) > 1e-3 || b.Max.Dist(sampled.Max) > 1e-3 {
			t.Fatalf("%+v: Bounds %v not tight (sampled %v)", a, b, sampled)
		}
		tol := math.Pow(10, -1-r.Float64()*3)
		pts := a.Flatten(tol, []Point{a.StartPoint()})
		if pts[len(pts)-1] != a.EndPoint() {
			t.Fatal("Flatten does not end at EndPoint")
		}
		cs := a.Cubics(tol, nil)
		if cs[0].P0 != a.StartPoint() || cs[len(cs)-1].P3 != a.EndPoint() {
			t.Fatal("Cubics ends")
		}
		for i, c := range cs {
			if i > 0 && cs[i-1].P3 != c.P0 {
				t.Fatal("Cubics not joined exactly")
			}
		}
		for i := 0; i <= 300; i++ {
			u := float64(i) / 300
			p := a.Eval(u)
			if d := geomPolyDist(pts, p); d > tol*(1+1e-9) {
				t.Fatalf("Flatten error %v > %v", d, tol)
			}
			// The cubic covering u, and its neighbours, are within tol.
			k := min(int(u*float64(len(cs))), len(cs)-1)
			d := math.Inf(1)
			for j := max(0, k-1); j <= min(len(cs)-1, k+1); j++ {
				_, dj := cs[j].Nearest(p, tol/1000)
				d = math.Min(d, dj)
			}
			if d > tol*1.001 {
				t.Fatalf("Cubics error %v > %v", d, tol)
			}
		}
		// Length against a fine polyline.
		ref := Polyline(a.Flatten(1e-6, []Point{a.StartPoint()})).Len()
		if l := a.Length(1e-9); math.Abs(l-ref) > 1e-4*(1+ref) {
			t.Fatalf("Length %v, polyline %v", l, ref)
		}
	}
}

func TestArcTransform(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 26))
	for range geomN(1000) {
		a := geomRandArc(r)
		m := Affine{r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64()}
		b, ok := a.Transform(m)
		if !ok {
			t.Fatal("Transform failed")
		}
		if b.Rx < b.Ry || b.Ry < 0 {
			t.Fatalf("radii %v %v", b.Rx, b.Ry)
		}
		for _, u := range []float64{0, 0.2, 0.5, 0.9, 1} {
			want := m.Apply(a.Eval(u))
			if d := b.Eval(u).Dist(want); d > 1e-8*(1+want.Len()+a.Rx+a.Ry)*(1+m.MaxScale()) {
				t.Fatalf("Transform: at %v got %v want %v (det %v)", u, b.Eval(u), want, m.Det())
			}
		}
	}
	if _, ok := (Arc{Rx: 1, Ry: 1, Sweep: 1}).Transform(Scale(1, 0)); ok {
		t.Error("singular transform ok")
	}
}

func TestSVGArcRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(27, 28))
	for range geomN(1000) {
		a := geomRandArc(r)
		if math.Abs(a.Sweep) >= 2*math.Pi || math.Abs(a.Sweep) < 1e-3 {
			continue
		}
		s, ok := a.SVG()
		if !ok {
			t.Fatal("SVG not ok")
		}
		b, ok := s.Center()
		if !ok {
			t.Fatal("Center not ok")
		}
		for _, u := range []float64{0, 0.3, 0.5, 1} {
			if d := a.Eval(u).Dist(b.Eval(u)); d > 1e-7*(1+a.Rx+a.Ry+a.Center.Len()) {
				t.Fatalf("round trip differs by %v at %v: %+v vs %+v", d, u, a, b)
			}
		}
	}
	// SVG spec example: radii too small are scaled up (B.2.5).
	s := SVGArc{From: Pt(0, 0), To: Pt(10, 0), Rx: 1, Ry: 1, Sweep: true}
	a, ok := s.Center()
	if !ok || math.Abs(a.Rx-5) > 1e-12 || a.Center.Dist(Pt(5, 0)) > 1e-12 || math.Abs(a.Sweep-math.Pi) > 1e-12 {
		t.Errorf("scaled-up arc %+v", a)
	}
	// Sweep true runs counter-clockwise (y up): from (0,0) to (10,0) it
	// passes below the chord.
	if a.Eval(0.5).Y >= 0 {
		t.Errorf("sweep direction: mid %v", a.Eval(0.5))
	}
	for _, bad := range []SVGArc{{From: Pt(1, 1), To: Pt(1, 1), Rx: 1, Ry: 1}, {To: Pt(1, 0), Rx: 0, Ry: 1}, {To: Pt(1, 0), Rx: math.NaN(), Ry: 1}} {
		if _, ok := bad.Center(); ok {
			t.Errorf("%+v ok", bad)
		}
	}
}

func TestBulge(t *testing.T) {
	// Quarter circle CCW from (1,0) to (0,1) around the origin.
	b := math.Tan(math.Pi / 8)
	a, ok := ArcFromBulge(Pt(1, 0), Pt(0, 1), b)
	if !ok || a.Center.Dist(Pt(0, 0)) > 1e-15 || math.Abs(a.Rx-1) > 1e-15 || math.Abs(a.Sweep-math.Pi/2) > 1e-15 {
		t.Errorf("ArcFromBulge %+v", a)
	}
	if a.StartPoint() != Pt(1, 0) || a.EndPoint().Dist(Pt(0, 1)) > 1e-15 {
		t.Errorf("ends %v %v", a.StartPoint(), a.EndPoint())
	}
	if got, ok := a.Bulge(); !ok || math.Abs(got-b) > 1e-15 {
		t.Errorf("Bulge %v", got)
	}
	r := rand.New(rand.NewPCG(29, 30))
	for range geomN(1000) {
		p0, p1 := geomRandPt(r, 100), geomRandPt(r, 100)
		bu := (r.Float64() - 0.5) * 6
		a, ok := ArcFromBulge(p0, p1, bu)
		if !ok {
			t.Fatal("not ok")
		}
		if a.StartPoint().Dist(p0) > 1e-9 || a.EndPoint().Dist(p1) > 1e-9*(1+math.Abs(bu)+1/math.Abs(bu)) {
			t.Fatalf("bulge %v: ends %v %v want %v %v", bu, a.StartPoint(), a.EndPoint(), p0, p1)
		}
		if got, _ := a.Bulge(); math.Abs(got-bu) > 1e-9*(1+math.Abs(bu)) {
			t.Fatalf("Bulge round trip %v vs %v", got, bu)
		}
	}
	for _, c := range [][3]float64{{1, 1, 0}, {0, 0, 0.5}, {1, 1, math.Inf(1)}} {
		if _, ok := ArcFromBulge(Pt(0, 0), Pt(c[0], c[1]), c[2]); ok {
			t.Errorf("%v ok", c)
		}
	}
	if _, ok := (Arc{Rx: 1, Ry: 2, Sweep: 1}).Bulge(); ok {
		t.Error("ellipse bulge ok")
	}
}

func TestCircleThrough(t *testing.T) {
	c, r, ok := CircleThrough(Pt(1e9+1, 1e9), Pt(1e9, 1e9+1), Pt(1e9-1, 1e9))
	if !ok || c.Dist(Pt(1e9, 1e9)) > 1e-6 || math.Abs(r-1) > 1e-9 {
		t.Errorf("CircleThrough %v %v %v", c, r, ok)
	}
	if _, _, ok := CircleThrough(Pt(0, 0), Pt(1, 1), Pt(2, 2)); ok {
		t.Error("collinear ok")
	}
}

func TestArcMisc(t *testing.T) {
	a := Arc{Center: Pt(1, 1), Rx: 2, Ry: 2, Start: 0, Sweep: math.Pi}
	if a.StartPoint() != Pt(3, 1) || a.EndPoint() != Pt(-1, 1) {
		t.Errorf("ends %v %v (quarter-turn sincos should be exact)", a.StartPoint(), a.EndPoint())
	}
	if l := a.Length(0); l != 2*math.Pi {
		t.Errorf("circular length %v", l)
	}
	rv := a.Reverse()
	if rv.StartPoint() != a.EndPoint() || rv.Eval(0.25).Dist(a.Eval(0.75)) > 1e-12 {
		t.Error("Reverse")
	}
	if _, ok := (Arc{Rx: 1, Ry: 1, Sweep: 2 * math.Pi}).SVG(); ok {
		t.Error("full circle SVG ok")
	}
	if !math.IsNaN((Arc{Rx: math.NaN()}).Length(1)) || !(Arc{Sweep: math.Inf(1)}).Bounds().IsEmpty() {
		t.Error("non-finite arc")
	}
	// A cubic approximating a circle around p: Nearest must not blow up.
	cs := (Arc{Rx: 10, Ry: 10, Sweep: math.Pi / 2}).Cubics(1, nil)
	if _, d := cs[0].Nearest(Pt(0, 0), 0); math.Abs(d-10) > 1e-3 {
		t.Errorf("Nearest on circle %v", d)
	}
}

func TestPath(t *testing.T) {
	var p Path
	p = p.MoveTo(Pt(0, 0)).LineTo(Pt(10, 0)).QuadTo(Pt(15, 5), Pt(10, 10)).CubicTo(Pt(5, 15), Pt(0, 15), Pt(0, 10)).Close()
	p = p.ArcTo(Arc{Center: Pt(50, 50), Rx: 5, Ry: 5, Sweep: math.Pi}, 0.01)
	if len(p) != 2 || !p[0].Closed || p[1].Closed {
		t.Fatalf("path structure %+v", p)
	}
	if p.Current().Dist(Pt(45, 50)) > 1e-12 {
		t.Errorf("Current %v", p.Current())
	}
	b := p.Bounds()
	want := Rect{Pt(0, 0), Pt(55, 55)}
	if b.Min.Dist(want.Min) > 1e-9 || b.Max.Dist(want.Max) > 1e-9 {
		t.Errorf("Bounds %v", b)
	}
	rings, open := p.Flatten(0.01)
	if len(rings) != 1 || len(open) != 1 {
		t.Fatalf("Flatten %d rings %d open", len(rings), len(open))
	}
	if rings[0].Locate(Pt(5, 5)) != Inside || rings[0].Locate(Pt(14, 1)) != Outside {
		t.Error("flattened ring")
	}
	// After Close the arc's subpath starts at the closed one's Start and
	// draws a line to the arc's start, as SVG does.
	if open[0][0] != Pt(0, 0) || open[0][1] != Pt(55, 50) {
		t.Errorf("arc subpath starts %v", open[0][:2])
	}
	m := Translate(1, 2)
	if tp := p.Transform(m); tp[0].Segs[1].P2 != Pt(11, 12) || tp[0].Start != Pt(1, 2) {
		t.Error("Transform")
	}
	if (PathSeg{Kind: SegCubic, P3: Pt(1, 2)}).End() != Pt(1, 2) {
		t.Error("End")
	}
	var q Path
	q = q.LineTo(Pt(1, 1))
	if len(q) != 1 || q[0].Start != (Point{}) {
		t.Error("LineTo on empty path")
	}
	if !Path(nil).Bounds().IsEmpty() {
		t.Error("empty Bounds")
	}
}
