package geom

import (
	"errors"
	"math"
	"math/rand/v2"
	"testing"
)

// crossFast must agree with crossExact in sign wherever it gives an
// answer, near its limits too, and must answer for exact differences.
func TestCrossFast(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 1))
	scales := []float64{1, 1e-60, 0x1p-448, 0x1p-451, 1e-160, 1e60, 1e153, 1e155, 1e300}
	for i := range 40000 {
		s := scales[i%len(scales)]
		coord := func() float64 { return s * (0.1 + r.Float64()) }
		if i%3 == 0 {
			coord = func() float64 { return math.Ldexp(float64(r.IntN(8)), math.Ilogb(s)) }
		}
		p, q := Point{coord(), coord()}, Point{coord(), coord()}
		c := Point{coord(), coord()}
		if i%2 == 0 {
			c = p.Lerp(q, r.Float64()) // nearly collinear
			if i%3 == 0 {
				c = Point{2*q.X - p.X, 2*q.Y - p.Y} // exactly
			}
		}
		got, ok := crossFast(c, p, c, q)
		want := crossExact(c, p, c, q)
		if ok && orientOf(got) != orientOf(want) {
			t.Fatalf("crossFast(%v, %v, %v) = %g, exact %g", p, q, c, got, want)
		}
		if !ok && i%3 == 0 && s >= 1e-60 && s <= 1e60 {
			t.Fatalf("crossFast(%v, %v, %v) gave no answer for whole multiples", p, q, c)
		}
	}
	// Large whole numbers whose products differ only below float64.
	const n = 1 << 30
	a, b := Point{}, Point{n + 1, n}
	if got, ok := crossFast(a, b, a, Point{n, n - 1}); !ok || got != -1 {
		t.Errorf("crossFast below one ulp = %g, %v, want -1, true", got, ok)
	}
}

func spikyRing(n int, scale float64) Ring {
	r := make(Ring, n)
	for i := range r {
		s, c := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		k := scale * (1 + 0.5*float64(i%2))
		r[i] = Point{k * c, k * s}
	}
	return r
}

// An orientation that needs math/big counts for more steps, so MaxWork
// bounds the time for coordinates of any size.
func TestValidateExactCost(t *testing.T) {
	lim := &Limits{MaxWork: 100000}
	for _, s := range []float64{1, 1e-60, 1e-120, 1e60, 1e120} {
		if err := (Polygon{Outer: spikyRing(1000, s)}).Validate(lim); err != nil {
			t.Errorf("scale %g: %v", s, err)
		}
	}
	for _, s := range []float64{1e-170, 1e-300, 1e200} {
		p := Polygon{Outer: spikyRing(1000, s)}
		if err := p.Validate(lim); !errors.Is(err, ErrTooLarge) {
			t.Errorf("scale %g: %v, want ErrTooLarge", s, err)
		}
		if err := p.Validate(nil); err != nil {
			t.Errorf("scale %g, default limits: %v", s, err)
		}
	}
	// Whatever the budget, a run that is cut short never reports a
	// wrong problem.
	p := Polygon{Outer: spikyRing(50, 1e-170), Holes: []Ring{spikyRing(50, 2e-171).Reverse()}}
	for w := int64(1); w < 60000; w += 101 {
		if err := p.Validate(&Limits{MaxWork: w}); err != nil && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("MaxWork %d: %v", w, err)
		}
	}
}

// Many polygons that touch at one point take time in proportion to
// their number (times its logarithm).
func TestValidateManyAtOnePoint(t *testing.T) {
	const n = 30000
	mp := make(MultiPolygon, n)
	for i := range mp {
		at := func(k float64) Point {
			s, c := math.Sincos(math.Pi * ((float64(i)+k)/n - 0.5) * 0.9)
			return Point{c, s}
		}
		mp[i].Outer = Ring{{}, at(0), at(0.5)}
	}
	if err := mp.Validate(nil); err != nil {
		t.Fatal(err)
	}
}

// A ring that crosses itself very often finishes, or fails, with a
// bounded number of steps.
func TestCleanTangledRing(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 2))
	ring := make(Ring, 1000)
	for i := range ring {
		ring[i] = Point{r.Float64(), r.Float64()}
	}
	rs := RingSet{Rings: []Ring{ring}}
	mp, err := Clean(rs, &BoolOptions{Limits: Limits{MaxWork: 1 << 25}})
	if err != nil {
		t.Fatal(err)
	}
	if err := mp.Validate(nil); err != nil {
		t.Error(err)
	}
	if _, err := Clean(rs, &BoolOptions{Limits: Limits{MaxWork: 1 << 22}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("small MaxWork: %v, want ErrTooLarge", err)
	}
}

// A simple ring with as many vertices as the default limit allows stays
// well within the default work limit, though tests take a quarter of it.
func TestLargeSimpleInput(t *testing.T) {
	const n = DefaultMaxVertices / 4
	ring := make(Ring, n)
	var squares []Ring
	for i := range ring {
		s, c := math.Sincos(2 * math.Pi * float64(i) / n)
		k := 1 + 0.1*math.Sin(float64(i)*0.01)
		ring[i] = Point{k * c, k * s}
	}
	for i := range n / 4 {
		x, y := float64(2*(i%256)), float64(2*(i/256))
		squares = append(squares, Ring{{x, y}, {x + 1, y}, {x + 1, y + 1}, {x, y + 1}})
	}
	// Steps grow a little faster than n: leave room for that.
	opt := &BoolOptions{Limits: Limits{MaxWork: DefaultMaxWork / 4 * 8 / 10}}
	for i, rings := range [][]Ring{{ring}, squares} {
		mp, err := Clean(RingSet{Rings: rings}, opt)
		if err != nil {
			t.Errorf("input %d: %v", i, err)
		} else if len(mp) != len(rings) {
			t.Errorf("input %d: %d polygons, want %d", i, len(mp), len(rings))
		}
	}
}

// A hatch of long diagonal stripes, whose edges' boxes nearly all
// overlap, fits the default limits.
func TestDiagonalHatch(t *testing.T) {
	const n = 5000
	rings := make([]Ring, n)
	for i := range rings {
		x := float64(i)
		rings[i] = Ring{{x, 0}, {x + 0.5, 0}, {x + 0.5 + 1e5, 1e5}, {x + 1e5, 1e5}}
	}
	mp, err := Clean(RingSet{Rings: rings}, nil)
	if err != nil || len(mp) != n {
		t.Fatalf("%d polygons, %v", len(mp), err)
	}
	if err := mp.Validate(nil); err != nil {
		t.Error(err)
	}
}

// Large input without crossings costs about the same however it is
// turned: long parallel lines, combs, and stripes cut to a circle, whose
// bounding boxes contain each other.
func TestWorkAtAnyAngle(t *testing.T) {
	const n = 8000
	// An eighth of the default budget.
	opt := BoolOptions{Limits: Limits{MaxWork: DefaultMaxWork / 8}}
	for _, u := range []Point{{1, 0}, {0, 1}, {0.8, 0.6}, {math.Sqrt2 / 2, math.Sqrt2 / 2}, {-0.28, 0.96}} {
		turn := func(x, y float64) Point { return Point{x*u.X - y*u.Y, x*u.Y + y*u.X} }
		var hatch []Polyline
		var comb, zigzag Ring
		var stripes MultiPolygon
		for i := range n {
			y := float64(i)
			hatch = append(hatch, Polyline{turn(y, y), turn(y+1e5, y)})
			comb = append(comb, turn(0, y), turn(1e5, y+0.25), turn(0, y+0.5))
			if i%2 == 0 {
				zigzag = append(zigzag, turn(0, y), turn(1e5, y))
			} else {
				zigzag = append(zigzag, turn(1e5, y), turn(0, y))
			}
			c := (y+0.5)/n*1.98 - 0.99
			h := math.Sqrt(1 - c*c)
			stripes = append(stripes, Polygon{Outer: Ring{turn(-h, c), turn(h, c), turn(h, c+0.5/n), turn(-h, c+0.5/n)}})
		}
		comb = append(comb, turn(-1, n), turn(-1, 0))
		check := func(name string, want int, mp MultiPolygon, err error) {
			if err != nil || len(mp) != want {
				t.Errorf("%s at %v: %d polygons, %v; want %d", name, u, len(mp), err, want)
			} else if err := mp.Validate(&opt.Limits); err != nil {
				t.Errorf("%s at %v: %v", name, u, err)
			}
		}
		oo := &OffsetOptions{BoolOptions: opt}
		mp, err := OffsetPolylines(hatch, 0.2, EndButt, oo)
		check("hatch", n, mp, err)
		mp, err = OffsetPolylines([]Polyline{Polyline(zigzag)}, 0.2, EndButt, oo)
		check("zigzag", 1, mp, err)
		mp, err = Clean(RingSet{Rings: []Ring{comb}}, &opt)
		check("comb", 1, mp, err)
		mp, err = Clean(stripes.RingSet(), &opt)
		check("stripes", n, mp, err)
	}
	// A comb as large as the default limits allow.
	var big Ring
	for i := range DefaultMaxVertices/4 - 1 {
		y := float64(i)
		big = append(big, Pt(1e5, y), Pt(1, y+0.3), Pt(1, y+0.6), Pt(1e5, y+0.9))
	}
	big = append(big, Pt(0, DefaultMaxVertices/4), Pt(0, -1))
	if err := (Polygon{Outer: big}).Validate(nil); err != nil {
		t.Error(err)
	}
}
