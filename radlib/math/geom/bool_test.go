package geom

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// boolOracle reports whether p is in op(subject, clip), with ok false
// when p lies on an input ring.
func boolOracle(op BoolOp, s, c RingSet, p Point) (in, ok bool) {
	ls, lc := LocateRings(p, s.Rings, s.Rule), LocateRings(p, c.Rings, c.Rule)
	if ls == Boundary || lc == Boundary {
		return false, false
	}
	return op.apply(ls == Inside, lc == Inside), true
}

// nearEdge reports whether p lies within d of an edge of the rings.
func nearEdge(p Point, d float64, ringSets ...[]Ring) bool {
	for _, rs := range ringSets {
		for _, r := range rs {
			for i := range r {
				// NaN (overflow inside Dist for huge coordinates) counts
				// as near, so that such samples are skipped.
				if !(scaledDist(r[i], r[(i+1)%len(r)], p) >= d) {
					return true
				}
			}
		}
	}
	return false
}

// scaledDist is Segment.Dist computed after scaling by a power of two,
// so that it neither overflows nor underflows.
func scaledDist(a, b, p Point) float64 {
	m := max(math.Abs(a.X), math.Abs(a.Y), math.Abs(b.X), math.Abs(b.Y), math.Abs(p.X), math.Abs(p.Y))
	if m == 0 {
		return 0
	}
	_, e := math.Frexp(m)
	sc := func(q Point) Point { return Pt(math.Ldexp(q.X, -e), math.Ldexp(q.Y, -e)) }
	return math.Ldexp(Segment{sc(a), sc(b)}.Dist(sc(p)), e)
}

// gridOf returns the grid the engine picks for the inputs.
func gridOf(t testing.TB, opt *BoolOptions, rss ...RingSet) float64 {
	m := 0.0
	for _, rs := range rss {
		for _, r := range rs.Rings {
			for _, p := range r {
				m = max(m, math.Abs(p.X), math.Abs(p.Y))
			}
		}
	}
	g, err := chooseGrid("test", m, opt.grid())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// checkResult checks that out is valid, lies on the grid g, and agrees
// with in at sample points (random ones in box, and ones near the
// vertices of the inputs and the output) further than margin from any
// input or output edge.
func checkResult(t testing.TB, name string, out MultiPolygon, g, margin float64, box Rect, rng *rand.Rand, inputs [][]Ring, in func(Point) (bool, bool)) {
	t.Helper()
	if err := out.Validate(nil); err != nil {
		t.Fatalf("%s: invalid output %v: %v", name, out, err)
	}
	for _, r := range out.Rings() {
		for _, p := range r {
			if p.X/g != math.Round(p.X/g) || p.Y/g != math.Round(p.Y/g) {
				t.Fatalf("%s: vertex %v not on grid %v", name, p, g)
			}
		}
	}
	var samples []Point
	for range 40 {
		samples = append(samples, Pt(box.Min.X+rng.Float64()*box.Dx(), box.Min.Y+rng.Float64()*box.Dy()))
	}
	near := func(rs []Ring) {
		var pts []Point
		for _, r := range rs {
			pts = append(pts, r...)
		}
		if len(pts) > 60 {
			rng.Shuffle(len(pts), func(i, j int) { pts[i], pts[j] = pts[j], pts[i] })
			pts = pts[:60]
		}
		for _, p := range pts {
			for range 2 {
				a := rng.Float64() * 2 * math.Pi
				d := margin * (1 + 3*rng.Float64())
				samples = append(samples, Pt(p.X+d*math.Cos(a), p.Y+d*math.Sin(a)))
			}
		}
	}
	for _, rs := range inputs {
		near(rs)
	}
	outRings := out.Rings()
	near(outRings)
	for _, p := range samples {
		if nearEdge(p, margin, append(inputs, outRings)...) {
			continue
		}
		want, ok := in(p)
		if !ok {
			continue
		}
		got := out.Locate(p)
		if got == Boundary {
			continue
		}
		if (got == Inside) != want {
			t.Fatalf("%s: at %v output says %v, want inside=%v\noutput %v", name, p, got, want, out)
		}
	}
}

func randomRingSet(rng *rand.Rand, size int, float bool) RingSet {
	rs := RingSet{Rule: FillRule(rng.IntN(4))}
	for range 1 + rng.IntN(3) {
		n := 3 + rng.IntN(6)
		r := make(Ring, n)
		for i := range r {
			if float {
				r[i] = Pt(rng.Float64()*float64(size), rng.Float64()*float64(size))
			} else {
				r[i] = Pt(float64(rng.IntN(size)), float64(rng.IntN(size)))
			}
		}
		rs.Rings = append(rs.Rings, r)
	}
	return rs
}

func TestBooleanOracle(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	n := 1500 * geomStress
	if testing.Short() {
		n = 200
	}
	for i := range n {
		size := 4 + rng.IntN(12)
		float := rng.IntN(4) == 0
		s, c := randomRingSet(rng, size, float), randomRingSet(rng, size, float)
		var opt *BoolOptions
		switch rng.IntN(4) {
		case 0:
			opt = &BoolOptions{Grid: 0.25}
		case 1:
			opt = &BoolOptions{Grid: 1}
		}
		op := BoolOp(rng.IntN(4))
		out, err := Boolean(op, s, c, opt)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		g := gridOf(t, opt, s, c)
		box := Rect{Pt(-1, -1), Pt(float64(size+1), float64(size+1))}
		name := fmt.Sprintf("case %d: %v of %v and %v", i, op, s, c)
		checkResult(t, name, out, g, 2*g, box, rng, [][]Ring{s.Rings, c.Rings},
			func(p Point) (bool, bool) { return boolOracle(op, s, c, p) })
	}
}

// randomRects returns a union of random axis-aligned rectangles on a
// small integer grid, as rings under NonZero.
func randomRects(rng *rand.Rand, size int) RingSet {
	var rs RingSet
	for range 1 + rng.IntN(4) {
		x0, y0 := rng.IntN(size), rng.IntN(size)
		x1, y1 := x0+1+rng.IntN(size-x0), y0+1+rng.IntN(size-y0)
		rs.Rings = append(rs.Rings, sq(float64(x0), float64(y0), float64(x1), float64(y1)))
	}
	return rs
}

// TestBooleanIdentities checks set identities exactly on rectilinear
// integer input, where snap rounding with Grid 1 moves nothing.
func TestBooleanIdentities(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	opt := &BoolOptions{Grid: 1}
	must := func(mp MultiPolygon, err error) MultiPolygon {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return mp
	}
	n := 500 * geomStress
	if testing.Short() {
		n = 100
	}
	for range n {
		ra, rb := randomRects(rng, 8), randomRects(rng, 8)
		a, b := must(Clean(ra, opt)), must(Clean(rb, opt))
		u := must(Union(a, b, opt))
		in := must(Intersection(a, b, opt))
		if u.Area()+in.Area() != a.Area()+b.Area() {
			t.Fatalf("areas: |A∪B| %v + |A∩B| %v != |A| %v + |B| %v\nA %v\nB %v", u.Area(), in.Area(), a.Area(), b.Area(), a, b)
		}
		x := must(Xor(a, b, opt))
		if want := must(Difference(u, in, opt)); !mpEqual(x, want) {
			t.Fatalf("xor %v != union − intersection %v", x, want)
		}
		if got := must(Union(b, a, opt)); !mpEqual(got, u) {
			t.Fatalf("union not commutative: %v vs %v", got, u)
		}
		if got := must(Intersection(b, a, opt)); !mpEqual(got, in) {
			t.Fatalf("intersection not commutative: %v vs %v", got, in)
		}
		if got := must(Union(a, a, opt)); !mpEqual(got, a) {
			t.Fatalf("A∪A = %v, want %v", got, a)
		}
		if got := must(Clean(a.RingSet(), opt)); !mpEqual(got, a) {
			t.Fatalf("Clean(A) = %v, want %v", got, a)
		}
		d := must(Difference(a, b, opt))
		if d.Area() != a.Area()-in.Area() {
			t.Fatalf("|A−B| %v != |A| %v − |A∩B| %v", d.Area(), a.Area(), in.Area())
		}
	}
}

func mpEqual(a, b MultiPolygon) bool {
	return slices.EqualFunc(a, b, func(p, q Polygon) bool {
		return slices.Equal(p.Outer, q.Outer) && slices.EqualFunc(p.Holes, q.Holes, func(x, y Ring) bool { return slices.Equal(x, y) })
	})
}

func TestBooleanCases(t *testing.T) {
	r := func(pts ...float64) Ring {
		var out Ring
		for i := 0; i+1 < len(pts); i += 2 {
			out = append(out, Pt(pts[i], pts[i+1]))
		}
		return out
	}
	set := func(rule FillRule, rings ...Ring) RingSet { return RingSet{Rings: rings, Rule: rule} }
	square := r(0, 0, 4, 0, 4, 4, 0, 4)
	var star []Ring
	for i := range 12 {
		a := float64(i) * math.Pi / 12
		p := Pt(math.Round(100*math.Cos(a)), math.Round(100*math.Sin(a)))
		star = append(star, Ring{p, p.Neg(), Pt(p.X+1, p.Y+1).Neg()})
	}
	var many []Ring
	for i := range 30 {
		many = append(many, r(0, float64(i)*1e-9, 10, 1, 10, 1+float64(i)*1e-9))
	}
	big := float64(1 << 50)
	cases := []struct {
		name string
		s, c RingSet
	}{
		{"empty", RingSet{}, RingSet{}},
		{"empty clip", set(NonZero, square), RingSet{}},
		{"shared edge", set(NonZero, square), set(NonZero, r(4, 0, 8, 0, 8, 4, 4, 4))},
		{"collinear overlap", set(NonZero, square), set(NonZero, r(2, 0, 6, 0, 6, 4, 2, 4))},
		{"vertex on edge", set(NonZero, square), set(NonZero, r(4, 2, 6, 0, 6, 4))},
		{"corner touch", set(NonZero, square), set(NonZero, r(4, 4, 8, 4, 8, 8, 4, 8))},
		{"zero area", set(NonZero, square), set(NonZero, r(1, 1, 2, 2, 3, 3))},
		{"spike", set(NonZero, r(0, 0, 4, 0, 4, 4, 4, 8, 4, 4, 0, 4)), set(NonZero, square)},
		{"repeated points", set(NonZero, r(0, 0, 0, 0, 4, 0, 4, 0, 4, 4, 0, 4, 0, 0)), set(NonZero, r(2, 2, 6, 2, 6, 6))},
		{"one and two points", set(NonZero, r(1, 1), r(1, 1, 3, 3)), set(NonZero, square)},
		{"bowtie nonzero", set(NonZero, r(0, 0, 4, 4, 4, 0, 0, 4)), set(NonZero, r(1, 1, 3, 1, 3, 3, 1, 3))},
		{"bowtie evenodd", set(EvenOdd, r(0, 0, 4, 4, 4, 0, 0, 4)), set(EvenOdd, r(1, 1, 3, 1, 3, 3, 1, 3))},
		{"bowtie positive", set(Positive, r(0, 0, 4, 4, 4, 0, 0, 4)), set(Negative, r(1, 1, 3, 1, 3, 3, 1, 3))},
		{"winding two", set(NonZero, square, r(1, 1, 3, 1, 3, 3, 1, 3)), set(EvenOdd, square, r(1, 1, 3, 1, 3, 3, 1, 3))},
		{"collinear", set(NonZero, r(0, 0, 1, 1, 2, 2, 3, 3)), set(NonZero, r(0, 0, 3, 3))},
		{"star of lines", set(NonZero, star...), set(EvenOdd, star[:5]...)},
		{"many through one pixel", set(NonZero, many...), set(NonZero, square)},
		{"hole touching", set(NonZero, square, r(2, 0, 3, 1, 1, 1)), set(NonZero, r(3, 3, 5, 3, 5, 5))},
		{"pinch", set(NonZero, r(0, 0, 4, 0, 4, 4, 2, 0.000001, 0, 4)), set(NonZero, r(1, 1, 3, 1, 3, 2, 1, 2))},
		{"grid limit", set(NonZero, r(0, 0, big, 0, big, big)), set(NonZero, r(-big, -big, big, 1, -big, big))},
		{"subnormal", set(NonZero, r(0, 0, 4e-320, 0, 4e-320, 4e-320, 0, 4e-320)), set(NonZero, r(2e-320, 2e-320, 6e-320, 2e-320, 6e-320, 6e-320))},
		{"tiny and huge", set(NonZero, r(0, 0, 1e-300, 0, 0, 1e-300)), set(NonZero, r(0, 0, 1e300, 0, 0, 1e300))},
	}
	rng := rand.New(rand.NewPCG(15, 16))
	for _, c := range cases {
		for op := OpUnion; op <= OpXor; op++ {
			out, err := Boolean(op, c.s, c.c, nil)
			if err != nil {
				t.Fatalf("%s %v: %v", c.name, op, err)
			}
			g := gridOf(t, nil, c.s, c.c)
			box := EmptyRect
			for _, rs := range [][]Ring{c.s.Rings, c.c.Rings} {
				for _, ring := range rs {
					box = box.Union(ring.Bounds())
				}
			}
			if box.IsEmpty() {
				if len(out) != 0 {
					t.Fatalf("%s %v: %v from empty input", c.name, op, out)
				}
				continue
			}
			checkResult(t, c.name+" "+op.String(), out, g, 2*g+box.Dx()*1e-12, box.Inset(-1), rng,
				[][]Ring{c.s.Rings, c.c.Rings}, func(p Point) (bool, bool) { return boolOracle(op, c.s, c.c, p) })
		}
	}
	// Known answers.
	got, _ := Union(MultiPolygon{{Outer: square}}, MultiPolygon{{Outer: r(4, 4, 8, 4, 8, 8, 4, 8)}}, nil)
	if len(got) != 2 {
		t.Errorf("corner-touching squares: %v, want two polygons", got)
	}
	got, _ = Clean(set(NonZero, r(0, 0, 4, 0, 4, 4, 2, 0, 0, 4)), &BoolOptions{Grid: 1})
	if len(got) != 2 || got.Area() != 8 {
		t.Errorf("self-touching ring: %v, want two triangles of area 8 in all", got)
	}
	twisted := Polygon{Outer: r(5, 1, 6, -1, 4, -1, 5, 1, 10, 1, 10, 10, 0, 10, 0, 1)}
	got, _ = Clean(MultiPolygon{twisted}.RingSet(), nil)
	if a := got.Area(); a != 90 { // the small loop turns the other way and is dropped
		t.Errorf("repairing a twisted outer ring: area %v, want 90", a)
	}
	got, _ = Clean(set(NonZero, square, r(2, 0, 1, 1, 3, 1)), &BoolOptions{Grid: 1})
	if len(got) != 1 || len(got[0].Holes) != 1 || got[0].Holes[0][0] != Pt(2, 0) {
		t.Errorf("hole touching outer: %v", got)
	}
}

func TestBooleanErrors(t *testing.T) {
	sqr := RingSet{Rings: []Ring{sq(0, 0, 1, 1)}}
	_, err := Boolean(OpUnion, sqr, RingSet{Rings: []Ring{sq(0, 0, 1, 1), {{0, 0}, {1, math.Inf(1)}}}}, nil)
	var ie *InputError
	if !errors.Is(err, ErrNonFinite) || !errors.As(err, &ie) || ie.Input != 1 || ie.Ring != 1 || ie.Vertex != 1 || ie.Op != "Boolean" {
		t.Errorf("NaN: %v", err)
	}
	if _, err := Boolean(BoolOp(9), sqr, sqr, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad op: %v", err)
	}
	if _, err := Boolean(OpUnion, RingSet{Rings: sqr.Rings, Rule: 7}, sqr, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad rule: %v", err)
	}
	if _, err := Boolean(OpUnion, sqr, sqr, &BoolOptions{Grid: -1}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad grid: %v", err)
	}
	if _, err := Boolean(OpUnion, RingSet{Rings: []Ring{sq(0, 0, 1<<51, 1)}}, sqr, &BoolOptions{Grid: 1}); !errors.Is(err, ErrRange) {
		t.Errorf("range: %v", err)
	}
	if _, err := Union(MultiPolygon{{Outer: sq(0, 0, 1, 1)}}, nil, &BoolOptions{Limits: Limits{MaxVertices: 3}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("vertex limit: %v", err)
	}
	var zig Ring
	for i := range 100 {
		zig = append(zig, Pt(float64(i), float64(i%2*100)))
	}
	zz := RingSet{Rings: []Ring{zig}}
	if _, err := Boolean(OpUnion, zz, RingSet{Rings: []Ring{zig.Transform(Translate(0.5, 0))}}, &BoolOptions{Limits: Limits{MaxIntersections: 10}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("crossing limit: %v", err)
	}
	// Ten crossings (eight with the square, two of eightB with itself)
	// fit a limit of ten, not of nine.
	eightA := RingSet{Rings: []Ring{{{0, 0}, {10, 0}, {10, 10}, {0, 10}}}}
	eightB := RingSet{Rings: []Ring{{{-1, 2}, {11, 2}, {11, 4}, {-1, 4}, {-1, 6}, {5, 6}, {5, 15}, {4, 15}}}}
	if _, err := Boolean(OpUnion, eightA, eightB, &BoolOptions{Limits: Limits{MaxIntersections: 10}}); err != nil {
		t.Errorf("ten crossings: %v", err)
	}
	if _, err := Boolean(OpUnion, eightA, eightB, &BoolOptions{Limits: Limits{MaxIntersections: 9}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("ten crossings, limit nine: %v", err)
	}
	if _, err := Boolean(OpUnion, zz, zz, &BoolOptions{Limits: Limits{MaxWork: 1000}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("work limit: %v", err)
	}
	var lines []Ring
	for i := range 1024 {
		lines = append(lines, Ring{{float64(i), 0}, {float64(1024 + i), 0}})
	}
	if _, err := Clean(RingSet{Rings: lines}, &BoolOptions{Grid: 1, Limits: Limits{MaxIntersections: 10000}}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("touch limit: %v", err)
	}
	for op := OpUnion; op <= OpXor+1; op++ {
		if op.String() == "" {
			t.Error("empty name")
		}
	}
}

func TestBooleanConcurrent(t *testing.T) {
	rng := rand.New(rand.NewPCG(17, 18))
	s, c := randomRingSet(rng, 50, true), randomRingSet(rng, 50, true)
	want, err := Boolean(OpXor, s, c, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan MultiPolygon)
	for range 4 {
		go func() {
			got, _ := Boolean(OpXor, s, c, nil)
			done <- got
		}()
	}
	for range 4 {
		if got := <-done; !mpEqual(got, want) {
			t.Fatal("results differ between runs")
		}
	}
}

func FuzzBoolean(f *testing.F) {
	f.Add(byte(0), []byte{0, 0, 4, 0, 4, 4, 0, 4, 0xfe, 2, 2, 6, 2, 6, 6, 2, 6})
	f.Add(byte(0x13), []byte{0, 0, 4, 4, 4, 0, 0, 4, 0xfe, 1, 1, 3, 1, 3, 3})
	f.Add(byte(0x22), []byte{0, 0, 8, 0, 8, 8, 0, 8, 0xff, 2, 2, 2, 6, 6, 6, 0xfe, 0, 0, 8, 8, 0, 8})
	f.Fuzz(func(t *testing.T, mode byte, data []byte) {
		var sets [2]RingSet
		k := 0
		var ring []byte
		flush := func() {
			if r := Ring(geomFuzzPoints(ring)); len(r) > 0 {
				sets[k].Rings = append(sets[k].Rings, r)
			}
			ring = nil
		}
		for _, b := range data {
			switch {
			case b == 0xff:
				flush()
			case b == 0xfe && k == 0:
				flush()
				k = 1
			default:
				ring = append(ring, b)
			}
		}
		flush()
		op := BoolOp(mode & 3)
		sets[0].Rule, sets[1].Rule = FillRule(mode>>2&3), FillRule(mode>>4&3)
		var opt *BoolOptions
		if mode&0x40 != 0 {
			opt = &BoolOptions{Grid: 0.5}
		}
		lim := Limits{MaxWork: 1 << 18}
		if opt == nil {
			opt = &BoolOptions{}
		}
		opt.Limits = lim
		out, err := Boolean(op, sets[0], sets[1], opt)
		if err != nil {
			if !errors.Is(err, ErrNonFinite) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrRange) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		g := gridOf(t, opt, sets[0], sets[1])
		box := EmptyRect
		for _, rs := range sets {
			for _, r := range rs.Rings {
				box = box.Union(r.Bounds())
			}
		}
		if box.IsEmpty() {
			return
		}
		rng := rand.New(rand.NewPCG(uint64(len(data)), uint64(mode)))
		checkResult(t, "fuzz", out, g, 2*g+1e-12*max(box.Dx(), box.Dy()), box.Inset(-1), rng,
			[][]Ring{sets[0].Rings, sets[1].Rings}, func(p Point) (bool, bool) { return boolOracle(op, sets[0], sets[1], p) })
	})
}

func BenchmarkUnion10k(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 2))
	a := MultiPolygon{{Outer: geomStarRing(rng, 10000, 1e6)}}
	c := MultiPolygon{{Outer: geomStarRing(rng, 10000, 1e6).Transform(Translate(3e5, 1e5))}}
	b.ResetTimer()
	for range b.N {
		if _, err := Union(a, c, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func TestAreaSign(t *testing.T) {
	rng := rand.New(rand.NewPCG(21, 22))
	for range 20000 {
		n := 3 + rng.IntN(6)
		r := make(Ring, n)
		scale := math.Ldexp(1, rng.IntN(200)-100)
		for i := range r {
			// Points near one line, so that the area nearly cancels.
			x := float64(rng.IntN(1000)) * scale
			r[i] = Pt(x, 3*x+float64(rng.IntN(3)-1)*math.Nextafter(scale, 0)*1e-14*float64(rng.IntN(2)))
		}
		if rng.IntN(10) == 0 {
			r = r.Transform(Scale(1e200, 1e200))
		}
		if got, want := areaSign(r), bruteArea(r).Sign(); got != want {
			t.Fatalf("areaSign(%v) = %d, want %d", r, got, want)
		}
	}
}

// Every point of the output boundary lies within √2·Grid of an input
// edge, and the older, tighter reading (Grid·√2/2) is really too small.
func TestBooleanBound(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 3))
	worst := 0.0
	for range 400 {
		ring := make(Ring, 3+r.IntN(20))
		for i := range ring {
			ring[i] = Pt(60*r.Float64(), 60*r.Float64())
		}
		mp, err := Clean(RingSet{Rings: []Ring{ring}}, &BoolOptions{Grid: 1})
		if err != nil {
			t.Fatal(err)
		}
		for _, out := range mp.Rings() {
			for i, a := range out {
				for k := range 8 {
					p := a.Lerp(out[(i+1)%len(out)], float64(k)/8)
					d := math.Inf(1)
					for j := range ring {
						d = min(d, Segment{ring[j], ring[(j+1)%len(ring)]}.Dist(p))
					}
					worst = max(worst, d)
				}
			}
		}
	}
	if worst > math.Sqrt2 || worst <= math.Sqrt2/2 {
		t.Errorf("largest distance %.4f, want over √2/2 and at most √2", worst)
	}
}

// Polygons of one input may overlap when each is valid by itself. An
// invalid one can cancel area of the others, so the docs say to clean it
// first.
func TestUnionInvalidPolygon(t *testing.T) {
	square := Polygon{Outer: Ring{Pt(0, 0), Pt(10, 0), Pt(10, 10), Pt(0, 10)}}
	bow := Polygon{Outer: Ring{Pt(1, 1), Pt(4, 4), Pt(4, 1), Pt(1, 4)}}
	area := func(polys ...Polygon) float64 {
		t.Helper()
		mp, err := UnionAll(polys, nil)
		if err != nil {
			t.Fatal(err)
		}
		return mp.Area()
	}
	if a := area(square, square.Transform(Translate(5, 0)), square); a != 150 {
		t.Errorf("overlapping valid polygons: area %v, want 150", a)
	}
	if a := area(square, bow); a >= 100 {
		t.Errorf("a bowtie no longer takes area away (%v): update the docs", a)
	}
	clean, err := Clean(MultiPolygon{bow}.RingSet(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := area(append(clean, square)...); a != 100 {
		t.Errorf("cleaned bowtie: area %v, want 100", a)
	}
}

// Input on the grid that needs no rounding gives the exact answer.
func TestOnGridExact(t *testing.T) {
	unit := &BoolOptions{Grid: 1}
	square := Polygon{Outer: Ring{{0, 0}, {1, 0}, {1, 1}, {0, 1}}}
	half := Polygon{Outer: Ring{{0, 0}, {1, 0}, {0, 1}}}
	other := Polygon{Outer: Ring{{1, 0}, {1, 1}, {0, 1}}}
	tri := Polygon{Outer: Ring{{3, 0}, {3, 1}, {2, 1}}}
	// The vertex (2, 0) is less than half a step from the edge to (5, 1).
	thin := Polygon{Outer: Ring{{2, 0}, {5, 0}, {5, 1}, {0, 0}}}
	want := func(name string, want Polygon, got MultiPolygon, err error) {
		t.Helper()
		if err != nil || !reflect.DeepEqual(got, MultiPolygon{want}) {
			t.Errorf("%s: %v, %v; want %v", name, got, err, want)
		}
	}
	for _, p := range []Polygon{half, other, tri} {
		mp, err := Clean(MultiPolygon{p}.RingSet(), unit)
		want("Clean", p, mp, err)
		mp, err = OffsetPolygons(MultiPolygon{p}, 0, &OffsetOptions{BoolOptions: *unit})
		want("OffsetPolygons by 0", p, mp, err)
	}
	mp, err := Clean(MultiPolygon{thin}.RingSet(), unit)
	want("Clean thin", Polygon{Outer: Ring{{0, 0}, {5, 0}, {5, 1}}}, mp, err)
	mp, err = Difference(MultiPolygon{square}, MultiPolygon{half}, unit)
	want("Difference", other, mp, err)
	mp, err = Intersection(MultiPolygon{square}, MultiPolygon{half}, unit)
	want("Intersection", half, mp, err)
	mp, err = MinkowskiSum(tri, square, unit)
	want("MinkowskiSum", Polygon{Outer: Ring{{3, 0}, {4, 0}, {4, 2}, {2, 2}, {2, 1}}}, mp, err)
	// Edges that cross at a grid point, next to a vertex they miss.
	bow := RingSet{Rings: []Ring{{{0, 0}, {4, 4}, {4, 0}, {0, 4}}}, Rule: EvenOdd}
	mp, err = Boolean(OpUnion, bow, MultiPolygon{tri.Transform(Translate(-1, 0))}.RingSet(), unit)
	area := 0.0
	for _, p := range mp {
		area += p.Area()
	}
	if err != nil || area != 8.5 {
		t.Errorf("crossing at a grid point: area %v, %v; want 8.5", area, err)
	}
	// A crossing that is rounded leaves shapes elsewhere alone.
	far := Ring{{102, 1}, {103, 0}, {103, 1}}
	mp, err = Clean(RingSet{Rings: []Ring{{{0, 0}, {5, 3}, {5, 0}, {0, 4}}, far}, Rule: EvenOdd}, unit)
	if err != nil || len(mp) == 0 || mp[len(mp)-1].Outer.Area() != 0.5 {
		t.Errorf("shape far from a crossing: %v, %v", mp, err)
	}
}

// Cleaning a result again on its own grid does not change it.
func TestCleanIdempotent(t *testing.T) {
	rng := rand.New(rand.NewPCG(31, 32))
	for i := range 1500 * geomStress {
		rs := RingSet{Rule: FillRule(rng.IntN(4))}
		size := 2 + rng.IntN(12)
		for range 1 + rng.IntN(3) {
			r := make(Ring, 3+rng.IntN(6))
			for j := range r {
				r[j] = Pt(float64(rng.IntN(size)), float64(rng.IntN(size)))
			}
			rs.Rings = append(rs.Rings, r)
		}
		for _, g := range []float64{1, 0.25, 0} {
			opt := &BoolOptions{Grid: g}
			once, err := Clean(rs, opt)
			if err != nil {
				t.Fatal(err)
			}
			if g == 0 {
				// The result reaches less far than the input, or as far, so
				// the automatic grid is at least as fine.
				opt = nil
			}
			again, err := Clean(once.RingSet(), opt)
			if err != nil || !reflect.DeepEqual(once, again) {
				t.Fatalf("input %d, grid %v: %v\nthen %v, %v", i, g, once, again, err)
			}
		}
	}
}

func TestRangeErrors(t *testing.T) {
	big := Polygon{Outer: Ring{{-1e308, -1e308}, {1e308, -1e308}, {1e308, 1e308}, {-1e308, 1e308}}}
	mid := Polygon{Outer: Ring{{0, 0}, {5e307, 0}, {5e307, 5e307}}}
	_, boolErr := Clean(MultiPolygon{big}.RingSet(), nil)
	_, sumErr := MinkowskiSum(mid, mid, nil)
	_, hugeErr := MinkowskiSum(big, big, nil)
	_, offErr := OffsetPolygons(MultiPolygon{big}, 1e308, nil)
	_, lineErr := OffsetPolylines([]Polyline{{{1e308, 0}}}, 1e308, EndRound, nil)
	for i, err := range []error{boolErr, sumErr, hugeErr, offErr, lineErr} {
		var in *InputError
		if !errors.Is(err, ErrRange) || errors.As(err, &in) || strings.Contains(err.Error(), "Inf") {
			t.Errorf("case %d: %v, want ErrRange and no vertex", i, err)
		}
	}
	if _, err := Clean(MultiPolygon{mid}.RingSet(), &BoolOptions{Grid: 1e308}); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "negative") {
		t.Errorf("huge grid: %v", err)
	}
}
