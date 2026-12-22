package geom

import (
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"testing"
)

// segsMeet reports whether the closed segments a–b and c–d share a
// point, with exact predicates.
func segsMeet(a, b, c, d Point) bool {
	o1, o2 := Orient(a, b, c), Orient(a, b, d)
	o3, o4 := Orient(c, d, a), Orient(c, d, b)
	if o1*o2 < 0 && o3*o4 < 0 {
		return true
	}
	on := func(p, q, r Point) bool { // r on p–q, given collinear
		return min(p.X, q.X) <= r.X && r.X <= max(p.X, q.X) && min(p.Y, q.Y) <= r.Y && r.Y <= max(p.Y, q.Y)
	}
	return o1 == 0 && on(a, b, c) || o2 == 0 && on(a, b, d) ||
		o3 == 0 && on(c, d, a) || o4 == 0 && on(c, d, b)
}

// regionsMeet reports whether the closed regions bounded by as and cs
// (NonZero) share a point: a vertex of one lies in the other, or two
// edges meet. With exact inputs the answer is exact.
func regionsMeet(as, cs []Ring, csOpen bool) bool {
	for _, r := range cs {
		for _, p := range r {
			if LocateRings(p, as, NonZero) != Outside {
				return true
			}
		}
	}
	if !csOpen {
		for _, r := range as {
			for _, p := range r {
				if LocateRings(p, cs, NonZero) != Outside {
					return true
				}
			}
		}
	}
	for _, a := range as {
		for i := range a {
			a0, a1 := a[i], a[(i+1)%len(a)]
			for _, c := range cs {
				n := len(c)
				if csOpen {
					n--
				}
				for j := 0; j < n; j++ {
					if segsMeet(a0, a1, c[j], c[(j+1)%len(c)]) {
						return true
					}
				}
			}
		}
	}
	return false
}

// reflectAt returns the rings q ↦ p − q. With p and the rings on
// coarse dyadic grids the result is exact.
func reflectAt(p Point, rs []Ring) []Ring {
	out := make([]Ring, len(rs))
	for i, r := range rs {
		out[i] = make(Ring, len(r))
		for j, q := range r {
			out[i][j] = p.Sub(q)
		}
	}
	return out
}

// checkMinkowski samples points and checks out against the exact
// definition: p is in A ⊕ B when A and p − B meet (for a sweep, when
// p − shape meets the path). Points within 4 grid steps of out's
// boundary are skipped (the result is within 3 of the exact one).
func checkMinkowski(t *testing.T, out MultiPolygon, a []Ring, b []Ring, sweep bool, g float64, rng *rand.Rand, n int) {
	t.Helper()
	if err := out.Validate(nil); err != nil {
		t.Fatalf("invalid result: %v", err)
	}
	box := EmptyRect
	for _, r := range a {
		box = box.Union(r.Bounds())
	}
	bb := EmptyRect
	for _, r := range b {
		bb = bb.Union(r.Bounds())
	}
	if box.IsEmpty() || bb.IsEmpty() {
		return
	}
	box = Rect{box.Min.Add(bb.Min), box.Max.Add(bb.Max)}.Inset(-1)
	outRings := out.Rings()
	for range n {
		// Points on a 2^-20 grid keep p − q exact.
		p := Pt(math.Round((box.Min.X+rng.Float64()*box.Dx())*0x1p20)/0x1p20,
			math.Round((box.Min.Y+rng.Float64()*box.Dy())*0x1p20)/0x1p20)
		if distToRings(p, outRings, false) <= 4*g+1e-9 {
			continue
		}
		var want bool
		if sweep {
			want = regionsMeet(reflectAt(p, a), b, true)
		} else {
			want = regionsMeet(a, reflectAt(p, b), false)
		}
		if got := out.Locate(p) == Inside; got != want {
			t.Fatalf("at %v: inside=%v, want %v\na=%v\nb=%v", p, got, want, a, b)
		}
	}
}

func TestMinkowskiSumOracle(t *testing.T) {
	rng := rand.New(rand.NewPCG(41, 42))
	n := 200 * geomStress
	if testing.Short() {
		n = 40
	}
	for range n {
		a := randomValid(t, rng, 4+rng.IntN(10))[0]
		b := randomValid(t, rng, 2+rng.IntN(6))[0]
		g := 1.0 / 64
		out, err := MinkowskiSum(a, b, &BoolOptions{Grid: g})
		if err != nil {
			t.Fatal(err)
		}
		checkMinkowski(t, out, MultiPolygon{a}.Rings(), MultiPolygon{b}.Rings(), false, g, rng, 60)
		// The default grid gives the same region up to its own grid.
		def, err := MinkowskiSum(a, b, nil)
		if err != nil {
			t.Fatal(err)
		}
		perim := 0.0
		for _, r := range out.Rings() {
			perim += r.Perimeter()
		}
		if d := math.Abs(def.Area() - out.Area()); d > 2*g*perim {
			t.Fatalf("default grid area %v, grid 1/64 area %v", def.Area(), out.Area())
		}
	}
}

func TestMinkowskiConvex(t *testing.T) {
	rng := rand.New(rand.NewPCG(43, 44))
	n := 300 * geomStress
	if testing.Short() {
		n = 60
	}
	pts := func(k int) []Point {
		p := make([]Point, k)
		for i := range p {
			p[i] = Pt(float64(rng.IntN(64))/8-4, float64(rng.IntN(64))/8-4)
		}
		return p
	}
	for range n {
		ha, hb := ConvexHull(pts(3+rng.IntN(12))), ConvexHull(pts(3+rng.IntN(12)))
		if len(ha) < 3 || len(hb) < 3 {
			continue
		}
		var sums []Point
		for _, p := range ha {
			for _, q := range hb {
				sums = append(sums, p.Add(q))
			}
		}
		opt := &BoolOptions{Grid: 1.0 / 64}
		want, err := Clean(RingSet{Rings: []Ring{ConvexHull(sums)}}, opt)
		if err != nil {
			t.Fatal(err)
		}
		got, err := MinkowskiSum(Polygon{Outer: ha}, Polygon{Outer: hb}, opt)
		if err != nil || !mpEqual(got, want) {
			t.Fatalf("convex sum of %v and %v: %v, want %v, %v", ha, hb, got, want, err)
		}
		// The general path gives the same answer.
		g := opt.Grid
		ca, _ := Clean(RingSet{Rings: []Ring{ha}}, opt)
		cb, _ := Clean(RingSet{Rings: []Ring{hb}}, opt)
		pieces := sumPieces(gridRings(ca.Rings(), g), gridRings(cb.Rings(), g))
		gen, err := Clean(RingSet{Rings: fromGridRings(pieces, g), Rule: Positive}, opt)
		if err != nil {
			t.Fatal(err)
		}
		// Crossings inside the union snap to the grid and may leave a
		// vertex within a grid step of a hull edge.
		x, err := Xor(gen, want, opt)
		if err != nil || x.Area() > g*want[0].Outer.Perimeter() {
			t.Fatalf("general sum of %v and %v: %v, want %v, %v", ha, hb, gen, want, err)
		}
	}
}

func TestMinkowskiSweepOracle(t *testing.T) {
	rng := rand.New(rand.NewPCG(45, 46))
	n := 200 * geomStress
	if testing.Short() {
		n = 40
	}
	for range n {
		shape := randomValid(t, rng, 2+rng.IntN(6))[0]
		path := make(Polyline, 1+rng.IntN(6))
		for i := range path {
			path[i] = Pt(float64(rng.IntN(160))/8, float64(rng.IntN(160))/8)
		}
		g := 1.0 / 64
		out, err := MinkowskiSweep(shape, path, &BoolOptions{Grid: g})
		if err != nil {
			t.Fatal(err)
		}
		checkMinkowski(t, out, MultiPolygon{shape}.Rings(), []Ring{Ring(path)}, true, g, rng, 60)
	}
}

func TestMinkowskiCases(t *testing.T) {
	area := func(name string, mp MultiPolygon, err error, want float64, holes int) {
		t.Helper()
		nh := 0
		for _, p := range mp {
			nh += len(p.Holes)
		}
		if err != nil || mp.Area() != want || nh != holes {
			t.Errorf("%s: area %v with %d holes, want %v with %d, %v (%v)", name, mp.Area(), nh, want, holes, err, mp)
		}
		if err := mp.Validate(nil); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	unit := Polygon{Outer: sq(0, 0, 1, 1)}
	frame := Polygon{Outer: sq(0, 0, 10, 10), Holes: []Ring{sq(3, 3, 7, 7).Reverse()}}
	got, err := MinkowskiSum(frame, unit, nil)
	area("frame plus unit square", got, err, 121-9, 1)
	got, err = MinkowskiSum(unit, frame, nil)
	area("unit square plus frame", got, err, 121-9, 1)
	got, err = MinkowskiSum(frame, Polygon{Outer: sq(0, 0, 4, 4)}, nil)
	area("frame plus a square that fills the hole", got, err, 196, 0)
	got, err = MinkowskiSum(unit, Polygon{Outer: sq(5, 5, 6, 6)}, nil)
	area("two unit squares", got, err, 4, 0)
	if got[0].Outer.Bounds() != (Rect{Pt(5, 5), Pt(7, 7)}) {
		t.Errorf("two unit squares: bounds %v", got[0].Outer.Bounds())
	}
	// A clockwise input is read as positive, and a twisted one is
	// cleaned first.
	got, err = MinkowskiSum(Polygon{Outer: sq(0, 0, 2, 2).Reverse()}, unit, nil)
	area("clockwise input", got, err, 9, 0)
	bow := Polygon{Outer: Ring{{0, 0}, {2, 2}, {2, 0}, {0, 2}}}
	got, err = MinkowskiSum(bow, Polygon{Outer: Ring{{0, 0}, {0.5, 0}, {0, 0.5}}}, nil)
	if err != nil || got.Validate(nil) != nil || len(got) != 1 {
		t.Errorf("bowtie: %v, %v", got, err)
	}
	// No area: empty.
	for _, p := range []Polygon{{}, {Outer: Ring{{1, 1}}}, {Outer: Ring{{0, 0}, {1, 1}, {2, 2}}}} {
		if got, err := MinkowskiSum(p, unit, nil); err != nil || len(got) != 0 {
			t.Errorf("sum with %v: %v, %v", p, got, err)
		}
		if got, err := MinkowskiSum(unit, p, nil); err != nil || len(got) != 0 {
			t.Errorf("sum with %v: %v, %v", p, got, err)
		}
		if got, err := MinkowskiSweep(p, Polyline{{0, 0}, {1, 0}}, nil); err != nil || len(got) != 0 {
			t.Errorf("sweep of %v: %v, %v", p, got, err)
		}
	}
	// Sweeps.
	box := Polygon{Outer: sq(-1, -1, 1, 1)}
	got, err = MinkowskiSweep(box, Polyline{{0, 0}, {10, 0}}, nil)
	area("box along a line", got, err, 24, 0)
	got, err = MinkowskiSweep(box, Polyline{{3, 4}}, nil)
	area("box at a point", got, err, 4, 0)
	if got[0].Outer.Bounds() != (Rect{Pt(2, 3), Pt(4, 5)}) {
		t.Errorf("box at a point: bounds %v", got[0].Outer.Bounds())
	}
	got, err = MinkowskiSweep(box, Polyline{{0, 0}, {10, 0}, {10, 10}, {0, 10}, {0, 0}}, nil)
	area("box around a square", got, err, 144-64, 1)
	got, err = MinkowskiSweep(box, Polyline{{0, 0}, {10, 0}, {0, 0}, {0, 0}}, nil)
	area("box out and back", got, err, 24, 0)
	if got, err := MinkowskiSweep(box, nil, nil); err != nil || len(got) != 0 {
		t.Errorf("empty path: %v, %v", got, err)
	}
	// Erosion as the MinkowskiSum doc and example describe it.
	erode := func(a, b Polygon) (MultiPolygon, error) {
		box, bb := a.Bounds(), b.Bounds()
		outside, err := Difference(MultiPolygon{{Outer: box.Ring()}}, MultiPolygon{a}, nil)
		if err != nil {
			return nil, err
		}
		var grown []Polygon
		for _, p := range outside {
			s, err := MinkowskiSum(p, b.Transform(Scale(-1, -1)), nil)
			if err != nil {
				return nil, err
			}
			grown = append(grown, s...)
		}
		inner := Rect{box.Min.Sub(bb.Min), box.Max.Sub(bb.Max)}
		if inner.IsEmpty() {
			return nil, nil
		}
		return Boolean(OpDifference, RingSet{Rings: []Ring{inner.Ring()}}, MultiPolygon(grown).RingSet(), nil)
	}
	square := Polygon{Outer: sq(0, 0, 10, 10)}
	holed := Polygon{Outer: sq(0, 0, 10, 10), Holes: []Ring{sq(4, 4, 6, 6).Reverse()}}
	for _, c := range []struct {
		name  string
		a, b  Polygon
		area  float64
		holes int
	}{
		{"erosion", square, Polygon{Outer: sq(-0.5, -0.5, 0.5, 0.5)}, 81, 0},
		{"erosion with a hole", holed, Polygon{Outer: sq(-0.5, -0.5, 0.5, 0.5)}, 72, 1},
		{"erosion by a far square", square, Polygon{Outer: sq(19.5, 19.5, 20.5, 20.5)}, 81, 0},
		{"erosion by a triangle", square, Polygon{Outer: Ring{{0, 0}, {2, 0}, {0, 2}}}, 64, 0},
		{"erosion to nothing", square, Polygon{Outer: sq(0, 0, 11, 1)}, 0, 0},
	} {
		got, err := erode(c.a, c.b)
		area(c.name, got, err, c.area, c.holes)
	}
	// Parts thinner than the grid vanish before the sum.
	got, err = MinkowskiSum(Polygon{Outer: sq(0, 0, 100, 0.2)}, unit, &BoolOptions{Grid: 0.5})
	area("thin input on a coarse grid", got, err, 0, 0)
	// A coarse grid.
	got, err = MinkowskiSum(Polygon{Outer: sq(0.1, 0.1, 1.1, 1.1)}, unit, &BoolOptions{Grid: 0.5})
	area("grid 0.5", got, err, 4, 0)
}

func TestMinkowskiErrors(t *testing.T) {
	unit := Polygon{Outer: sq(0, 0, 1, 1)}
	var ie *InputError
	_, err := MinkowskiSum(unit, Polygon{Outer: sq(0, 0, 1, 1), Holes: []Ring{{{0.5, math.NaN()}}}}, nil)
	if !errors.As(err, &ie) || ie.Input != 1 || ie.Ring != 1 || ie.Vertex != 0 || !errors.Is(err, ErrNonFinite) {
		t.Errorf("NaN in b: %v", err)
	}
	_, err = MinkowskiSweep(unit, Polyline{{0, 0}, {math.Inf(1), 0}}, nil)
	if !errors.As(err, &ie) || ie.Input != 1 || ie.Ring != 0 || ie.Vertex != 1 || !errors.Is(err, ErrNonFinite) {
		t.Errorf("Inf in path: %v", err)
	}
	_, err = MinkowskiSweep(Polygon{Outer: Ring{{math.NaN(), 0}}}, Polyline{{0, 0}}, nil)
	if !errors.As(err, &ie) || ie.Input != 0 || !errors.Is(err, ErrNonFinite) {
		t.Errorf("NaN in shape: %v", err)
	}
	if _, err := MinkowskiSum(Polygon{Outer: sq(0, 0, 1e308, 1e308)}, Polygon{Outer: sq(0, 0, 1e308, 1e308)}, nil); !errors.Is(err, ErrRange) {
		t.Errorf("too large: %v", err)
	}
	if _, err := MinkowskiSum(unit, unit, &BoolOptions{Grid: 1e-300}); !errors.Is(err, ErrRange) {
		t.Errorf("grid too fine: %v", err)
	}
	star := Polygon{Outer: geomStarRing(rand.New(rand.NewPCG(1, 2)), 60, 10)}
	lim := &BoolOptions{Limits: Limits{MaxVertices: 10000}}
	if _, err := MinkowskiSum(star, star, lim); !errors.Is(err, ErrTooLarge) {
		t.Errorf("4·60·60 raw vertices over 10000: %v", err)
	}
	if _, err := MinkowskiSweep(star, make(Polyline, 50), lim); err != nil {
		t.Errorf("a path of repeated points is one point: %v", err)
	}
	long := make(Polyline, 200)
	for i := range long {
		long[i] = Pt(float64(i), float64(i%2))
	}
	if _, err := MinkowskiSweep(star, long, lim); !errors.Is(err, ErrTooLarge) {
		t.Errorf("4·n·199 raw vertices over 10000: %v", err)
	}
	if _, err := MinkowskiSum(unit, unit, &BoolOptions{Limits: Limits{MaxVertices: 7}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("8 input vertices over 7: %v", err)
	}
}

func TestClipper2Minkowski(t *testing.T) {
	rng := rand.New(rand.NewPCG(47, 48))
	for _, raw := range loadClipper2(t, "minkowski.json") {
		var c struct {
			Name          string
			Pattern, Path []float64
			Result        [][]float64
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		pattern, path := c2Ring(c.Pattern), Polyline(c2Ring(c.Path))
		// Clipper2 sweeps every edge of the pattern, so a twisted
		// pattern counts as its NonZero region. MinkowskiSweep reads a
		// Polygon under Positive, so sweep each NonZero piece.
		opt := &BoolOptions{Grid: 1}
		parts, err := Clean(RingSet{Rings: []Ring{pattern}, Rule: NonZero}, opt)
		if err != nil {
			t.Fatal(err)
		}
		var swept []Polygon
		for _, p := range parts {
			s, err := MinkowskiSweep(p, path, opt)
			if err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
			swept = append(swept, s...)
		}
		out, err := UnionAll(swept, opt)
		if err != nil {
			t.Fatal(err)
		}
		compareClipper2(t, c.Name, out, c2Rings(c.Result), [][]Ring{{pattern}, {Ring(path)}}, rng, 1)
	}
}

func FuzzMinkowski(f *testing.F) {
	f.Add(byte(0), []byte{0, 0, 8, 0, 8, 8, 0, 8, 0xff, 0, 0, 2, 0, 0, 2})
	f.Add(byte(1), []byte{0, 0, 2, 0, 2, 2, 0xff, 0, 0, 8, 0, 8, 8, 0, 8})
	f.Add(byte(2), []byte{0, 0, 8, 0, 8, 8, 4, 2, 0, 8, 0xff, 3, 3, 5, 3, 5, 5})
	f.Fuzz(func(t *testing.T, mode byte, data []byte) {
		var rings []Ring
		var cur []byte
		for _, b := range append(data, 0xff) {
			if b == 0xff {
				if len(rings) < 4 {
					rings = append(rings, Ring(geomFuzzPoints(cur)))
				}
				cur = nil
				continue
			}
			cur = append(cur, b)
		}
		a := Polygon{Outer: rings[0]}
		var b Polygon
		if len(rings) > 1 {
			b.Outer = rings[1]
		}
		if len(rings) > 2 && mode&4 != 0 {
			a.Holes = rings[2:]
		}
		sweep := mode&1 != 0
		opt := &BoolOptions{Limits: Limits{MaxWork: 1 << 18, MaxVertices: 1 << 13}}
		exact := mode&2 != 0
		if exact {
			opt.Grid = 1.0 / 64
		}
		var out MultiPolygon
		var err error
		if sweep {
			out, err = MinkowskiSweep(a, Polyline(b.Outer), opt)
		} else {
			out, err = MinkowskiSum(a, b, opt)
		}
		if err != nil {
			if !errors.Is(err, ErrNonFinite) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrRange) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if err := out.Validate(nil); err != nil {
			t.Fatalf("invalid output: %v", err)
		}
		if !exact {
			return
		}
		// With grid 1/64 and small inputs the oracle is exact. The
		// inputs are cleaned as the functions clean them.
		m := 0.0
		for _, r := range append(MultiPolygon{a}.Rings(), b.Outer) {
			for _, p := range r {
				m = max(m, math.Abs(p.X), math.Abs(p.Y))
			}
		}
		if m > 64 {
			return
		}
		ca, err := Clean(MultiPolygon{a}.RingSet(), &BoolOptions{Grid: opt.Grid})
		if err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewPCG(uint64(len(data)), uint64(mode)))
		if sweep {
			path := gridRings([]Ring{b.Outer}, opt.Grid)[0]
			checkMinkowski(t, out, ca.Rings(), []Ring{fromGridRing(path, opt.Grid)}, true, opt.Grid, rng, 10)
			return
		}
		cb, err := Clean(MultiPolygon{b}.RingSet(), &BoolOptions{Grid: opt.Grid})
		if err != nil {
			t.Fatal(err)
		}
		checkMinkowski(t, out, ca.Rings(), cb.Rings(), false, opt.Grid, rng, 10)
	})
}

// BenchmarkMinkowskiSum sums a 100-point star with a 20-point star:
// 8000 parallelograms.
func BenchmarkMinkowskiSum(b *testing.B) {
	rng := rand.New(rand.NewPCG(3, 4))
	a, c := Polygon{Outer: geomStarRing(rng, 100, 100)}, Polygon{Outer: geomStarRing(rng, 20, 10)}
	for b.Loop() {
		if _, err := MinkowskiSum(a, c, nil); err != nil {
			b.Fatal(err)
		}
	}
}
