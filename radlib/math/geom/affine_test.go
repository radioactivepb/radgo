package geom

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestAffine(t *testing.T) {
	if Rotate(math.Pi/2).Apply(Pt(1, 0)) != Pt(0, 1) || Rotate(-math.Pi).Apply(Pt(1, 2)) != Pt(-1, -2) {
		t.Error("quarter-turn rotations are not exact")
	}
	m := Scale(2, 3).Then(Translate(1, 1))
	if m.Apply(Pt(1, 1)) != Pt(3, 4) {
		t.Errorf("Then order: %v", m.Apply(Pt(1, 1)))
	}
	if m.ApplyVector(Pt(1, 1)) != Pt(2, 3) {
		t.Error("ApplyVector")
	}
	if AffineFromArray(m.Array()) != m {
		t.Error("Array round trip")
	}
	if p := RotateAbout(math.Pi, Pt(5, 5)).Apply(Pt(6, 5)); p.Dist(Pt(4, 5)) > 1e-12 {
		t.Errorf("RotateAbout %v", p)
	}
	if p := Skew(math.Pi/4, 0).Apply(Pt(0, 2)); p.Dist(Pt(2, 2)) > 1e-12 {
		t.Errorf("Skew %v", p)
	}
	if !Identity.IsIdentity() || m.IsIdentity() {
		t.Error("IsIdentity")
	}
	if _, ok := Scale(0, 1).Invert(); ok {
		t.Error("singular Invert ok")
	}
	if _, ok := (Affine{A: math.NaN(), D: 1}).Invert(); ok {
		t.Error("NaN Invert ok")
	}
	r := rand.New(rand.NewPCG(35, 36))
	for range 1000 {
		m := Affine{r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64(), r.NormFloat64()}
		inv, ok := m.Invert()
		if !ok {
			continue
		}
		p := geomRandPt(r, 10)
		if q := inv.Apply(m.Apply(p)); q.Dist(p) > 1e-9*(1+1/math.Abs(m.Det())) {
			t.Fatalf("Invert: %v -> %v", p, q)
		}
		if q := m.Then(inv).Apply(p); q.Dist(p) > 1e-9*(1+1/math.Abs(m.Det())) {
			t.Fatalf("Then(inv): %v", q)
		}
		// MaxScale bounds every stretch and is reached by some direction.
		s := m.MaxScale()
		best := 0.0
		for k := range 360 {
			v := Pt(math.Cos(float64(k)*math.Pi/180), math.Sin(float64(k)*math.Pi/180))
			l := m.ApplyVector(v).Len()
			if l > s*(1+1e-12) {
				t.Fatalf("MaxScale %v < stretch %v", s, l)
			}
			best = math.Max(best, l)
		}
		if best < s*0.999 {
			t.Fatalf("MaxScale %v not reached (%v)", s, best)
		}
		// svd2 reconstructs the matrix.
		sx, sy, phi, theta := svd2(m.A, m.C, m.B, m.D)
		rec := Rotate(theta).Then(Scale(sx, sy)).Then(Rotate(phi))
		if math.Abs(rec.A-m.A)+math.Abs(rec.B-m.B)+math.Abs(rec.C-m.C)+math.Abs(rec.D-m.D) > 1e-9*(1+s) {
			t.Fatalf("svd2 does not reconstruct %v: %v", m, rec)
		}
	}
}

func TestPointAndRect(t *testing.T) {
	p := Pt(3, 4)
	if p.Len() != 5 || p.Normalize() != Pt(0.6, 0.8) || (Point{}).Normalize() != (Point{}) {
		t.Error("Len/Normalize")
	}
	if p.Perp() != Pt(-4, 3) || p.Neg() != Pt(-3, -4) || p.Cross(Pt(1, 0)) != -4 || p.Dot(Pt(1, 1)) != 7 {
		t.Error("Perp/Neg/Cross/Dot")
	}
	if p.Lerp(Pt(0.1, 0.7), 1) != Pt(0.1, 0.7) || p.Lerp(Pt(0.1, 0.7), 0) != p {
		t.Error("Lerp ends")
	}
	type other struct{ X, Y float64 }
	o := PointsTo[other]([]Point{p})
	if o[0] != (other{3, 4}) || PointsFrom(o)[0] != p || PointsFrom[other](nil) != nil {
		t.Error("PointsFrom/To")
	}
	r := RectXYWH(10, 10, -4, 2)
	if r.Min != Pt(6, 10) || r.Max != Pt(10, 12) {
		t.Errorf("RectXYWH %v", r)
	}
	if x, y, w, h := r.XYWH(); x != 6 || y != 10 || w != 4 || h != 2 {
		t.Error("XYWH")
	}
	if !EmptyRect.IsEmpty() || (Rect{}).IsEmpty() || !(Rect{Pt(math.NaN(), 0), Pt(1, 1)}).IsEmpty() {
		t.Error("IsEmpty")
	}
	if BoundsOf() != EmptyRect || BoundsOf(Pt(1, 2), Pt(math.Inf(1), 0)) != (Rect{Pt(1, 2), Pt(1, 2)}) {
		t.Error("BoundsOf")
	}
	if !r.Contains(Pt(10, 12)) || r.Contains(Pt(10.1, 12)) || !r.ContainsRect(EmptyRect) {
		t.Error("Contains")
	}
	s := Rect{Pt(10, 12), Pt(20, 20)}
	if !r.Overlaps(s) || r.Intersect(s) != (Rect{Pt(10, 12), Pt(10, 12)}) || !r.Intersect(RectXYWH(50, 50, 1, 1)).IsEmpty() {
		t.Error("Overlaps/Intersect")
	}
	if r.Union(EmptyRect) != r || EmptyRect.Union(r) != r || r.Union(s) != (Rect{Pt(6, 10), Pt(20, 20)}) {
		t.Error("Union")
	}
	if !r.Inset(3).IsEmpty() || r.Inset(-1) != (Rect{Pt(5, 9), Pt(11, 13)}) || !EmptyRect.Inset(-5).IsEmpty() {
		t.Error("Inset")
	}
	if rt := r.Transform(Rotate(math.Pi / 2)); rt != (Rect{Pt(-12, 6), Pt(-10, 10)}) {
		t.Errorf("Transform %v", rt)
	}
	if r.Ring().Area() != 8 || EmptyRect.Ring() != nil {
		t.Error("Ring")
	}
	if r.Dx() != 4 || r.Dy() != 2 || EmptyRect.Dx() != 0 || r.Center() != Pt(8, 11) {
		t.Error("Dx/Dy/Center")
	}
	if Inside.String() != "inside" || Outside.String() != "outside" || Boundary.String() != "boundary" {
		t.Error("Location.String")
	}
}
