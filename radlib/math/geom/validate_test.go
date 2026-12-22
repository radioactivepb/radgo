package geom

import (
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"strings"
	"testing"
)

func sq(x0, y0, x1, y1 float64) Ring { return Ring{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} }

func TestValidateCases(t *testing.T) {
	ccw := func(r Ring) Ring { return r }
	cw := func(r Ring) Ring { return r.Reverse() }
	big10 := sq(0, 0, 10, 10)
	cases := []struct {
		name string
		mp   MultiPolygon
		want Problem // NoProblem means valid
		ring int
	}{
		{"empty polygon", MultiPolygon{{}}, NoProblem, 0},
		{"empty multipolygon", nil, NoProblem, 0},
		{"square", MultiPolygon{{Outer: big10}}, NoProblem, 0},
		{"closed square", MultiPolygon{{Outer: append(sq(0, 0, 1, 1), Pt(0, 0))}}, NoProblem, 0},
		{"repeated points", MultiPolygon{{Outer: Ring{{0, 0}, {0, 0}, {1, 0}, {1, 0}, {1, 1}, {0, 0}}}}, NoProblem, 0},
		{"collinear vertex", MultiPolygon{{Outer: Ring{{0, 0}, {1, 0}, {2, 0}, {2, 2}}}}, NoProblem, 0},
		{"one point", MultiPolygon{{Outer: Ring{{1, 1}}}}, TooFewPoints, 0},
		{"two points", MultiPolygon{{Outer: Ring{{1, 1}, {2, 2}, {1, 1}}}}, TooFewPoints, 0},
		{"flat", MultiPolygon{{Outer: Ring{{0, 0}, {1, 1}, {2, 2}}}}, TooFewPoints, 0},
		{"holes without outer", MultiPolygon{{Holes: []Ring{cw(sq(0, 0, 1, 1))}}}, TooFewPoints, 0},
		{"bowtie", MultiPolygon{{Outer: Ring{{0, 0}, {2, 2}, {2, 0}, {0, 2}}}}, SelfIntersection, 0},
		{"figure eight at vertex", MultiPolygon{{Outer: Ring{{0, 0}, {1, 0}, {1, 1}, {2, 1}, {2, 2}, {1, 2}, {1, 1}, {0, 1}}}}, SelfIntersection, 0},
		{"vertex on own edge", MultiPolygon{{Outer: Ring{{0, 0}, {4, 0}, {4, 4}, {2, 0}, {0, 4}}}}, SelfIntersection, 0},
		{"spike", MultiPolygon{{Outer: Ring{{0, 0}, {4, 0}, {6, 0}, {4, 0}, {4, 4}}}}, SelfIntersection, 0},
		{"spike back", MultiPolygon{{Outer: Ring{{0, 0}, {4, 0}, {2, 0}, {4, 4}}}}, SelfIntersection, 0},
		{"clockwise outer", MultiPolygon{{Outer: cw(big10)}}, WrongOrientation, 0},
		{"ccw hole", MultiPolygon{{Outer: big10, Holes: []Ring{ccw(sq(2, 2, 4, 4))}}}, WrongOrientation, 1},
		{"hole", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(2, 2, 4, 4))}}}, NoProblem, 0},
		{"hole outside", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(12, 2, 14, 4))}}}, HoleOutside, 1},
		{"hole crossing", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(8, 2, 14, 4))}}}, RingsCross, 0},
		{"hole sharing edge", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(0, 2, 4, 4))}}}, RingsCross, 0},
		{"hole touching at vertex", MultiPolygon{{Outer: big10, Holes: []Ring{cw(Ring{{5, 0}, {6, 2}, {4, 2}})}}}, NoProblem, 0},
		{"hole touching at corner", MultiPolygon{{Outer: big10, Holes: []Ring{cw(Ring{{0, 0}, {2, 1}, {1, 2}})}}}, NoProblem, 0},
		{"hole touching twice", MultiPolygon{{Outer: big10, Holes: []Ring{cw(Ring{{0, 5}, {5, 4}, {10, 5}, {5, 6}})}}}, DisconnectedInterior, 1},
		{"hole outside touching", MultiPolygon{{Outer: big10, Holes: []Ring{cw(Ring{{10, 5}, {12, 4}, {12, 6}})}}}, HoleOutside, 1},
		{"hole outside touching all", MultiPolygon{{Outer: big10, Holes: []Ring{cw(Ring{{10, 2}, {10, 8}, {10, 5}})}}}, TooFewPoints, 1},
		{"hole crossing at vertex", MultiPolygon{{Outer: big10, Holes: []Ring{cw(Ring{{8, 5}, {10, 4}, {12, 5}, {10, 6}})}}}, RingsCross, 0},
		{"nested holes", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(1, 1, 9, 9)), cw(sq(3, 3, 5, 5))}}}, NestedHole, 2},
		{"equal holes", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(1, 1, 3, 3)), cw(sq(1, 1, 3, 3))}}}, RingsCross, 1},
		{"holes touching", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(1, 1, 3, 3)), cw(sq(3, 3, 5, 5))}}}, NoProblem, 0},
		{"holes touching twice", MultiPolygon{{Outer: big10, Holes: []Ring{
			cw(Ring{{2, 2}, {4, 2.5}, {6, 2}, {4, 4}}), cw(Ring{{2, 2}, {4, 0.5}, {6, 2}, {4, 1.5}})}}}, DisconnectedInterior, 2},
		{"holes chain to outer", MultiPolygon{{Outer: big10, Holes: []Ring{
			cw(Ring{{0, 5}, {3, 4}, {5, 5}, {3, 6}}), cw(Ring{{5, 5}, {7, 4}, {10, 5}, {7, 6}})}}}, DisconnectedInterior, 2},
		{"three rings one point", MultiPolygon{{Outer: big10, Holes: []Ring{
			cw(Ring{{5, 0}, {7, 2}, {6, 3}}), cw(Ring{{5, 0}, {4, 3}, {3, 2}})}}}, NoProblem, 0},
		{"two polygons", MultiPolygon{{Outer: sq(0, 0, 1, 1)}, {Outer: sq(2, 0, 3, 1)}}, NoProblem, 0},
		{"two polygons touching", MultiPolygon{{Outer: sq(0, 0, 1, 1)}, {Outer: sq(1, 1, 2, 2)}}, NoProblem, 0},
		{"two polygons sharing edge", MultiPolygon{{Outer: sq(0, 0, 1, 1)}, {Outer: sq(1, 0, 2, 1)}}, RingsCross, 0},
		{"two polygons crossing", MultiPolygon{{Outer: sq(0, 0, 2, 2)}, {Outer: sq(1, 1, 3, 3)}}, PolygonsOverlap, 0},
		{"polygon inside polygon", MultiPolygon{{Outer: big10}, {Outer: sq(2, 2, 3, 3)}}, PolygonsOverlap, 1},
		{"island in hole", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(2, 2, 8, 8))}}, {Outer: sq(4, 4, 6, 6)}}, NoProblem, 0},
		{"island touching hole", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(2, 2, 8, 8))}}, {Outer: Ring{{2, 2}, {6, 4}, {4, 6}}}}, NoProblem, 0},
		{"island around hole", MultiPolygon{{Outer: big10, Holes: []Ring{cw(sq(4, 4, 6, 6))}}, {Outer: sq(3, 3, 7, 7)}}, PolygonsOverlap, 2},
		{"inscribed polygon", MultiPolygon{{Outer: sq(0, 0, 4, 4)}, {Outer: Ring{{2, 0}, {4, 2}, {2, 4}, {0, 2}}}}, PolygonsOverlap, 1},
		{"hole inscribed", MultiPolygon{{Outer: sq(0, 0, 4, 4), Holes: []Ring{cw(Ring{{2, 0}, {4, 2}, {2, 4}, {0, 2}})}}}, DisconnectedInterior, 1},
	}
	for _, c := range cases {
		var err error
		if len(c.mp) == 1 {
			err = c.mp[0].Validate(nil)
		} else {
			err = c.mp.Validate(nil)
		}
		if c.want == NoProblem {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		} else {
			var ie *InputError
			if !errors.As(err, &ie) || !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: got %v, want %v", c.name, err, c.want)
				continue
			}
			if ie.Problem != c.want || ie.Ring != c.ring {
				t.Errorf("%s: got %v (ring %d), want %v (ring %d)", c.name, err, ie.Ring, c.want, c.ring)
			}
		}
		if got := bruteValid(c.mp); got != (c.want == NoProblem) {
			t.Errorf("%s: brute-force validator says valid=%v", c.name, got)
		}
	}
}

func TestValidateErrors(t *testing.T) {
	p := Polygon{Outer: sq(0, 0, 1, 1), Holes: []Ring{{{0.2, 0.2}, {math.NaN(), 0.5}, {0.5, 0.2}}}}
	err := p.Validate(nil)
	var ie *InputError
	if !errors.Is(err, ErrNonFinite) || !errors.As(err, &ie) || ie.Ring != 1 || ie.Vertex != 1 {
		t.Fatalf("NaN: %v", err)
	}
	big := Polygon{Outer: make(Ring, 100)}
	for i := range big.Outer {
		big.Outer[i] = Pt(math.Cos(float64(i)), math.Sin(float64(i)))
	}
	if err := big.Validate(&Limits{MaxVertices: 50}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("vertex limit: %v", err)
	}
	if err := big.Validate(&Limits{MaxWork: 10}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("work limit: %v", err)
	}
	err = Polygon{Outer: Ring{{0, 0}, {2, 2}, {2, 0}, {0, 2}}}.Validate(nil)
	if !errors.As(err, &ie) || ie.At != Pt(1, 1) || ie.Vertex != 0 {
		t.Fatalf("bowtie: %#v", err)
	}
	if s := err.Error(); !strings.Contains(s, "self-intersection at (1, 1)") || !strings.HasPrefix(s, "geom: Validate: ring 0 vertex 0") {
		t.Fatalf("message: %q", s)
	}
	// Many holes touching the outer ring at one point each.
	outer := sq(0, 0, 1000, 10)
	var holes []Ring
	for x := 0.0; x < 1000; x += 2 {
		holes = append(holes, Ring{{x + 1, 0}, {x + 0.5, 1}, {x + 1.5, 1}})
	}
	if err := (Polygon{Outer: outer, Holes: holes}).Validate(&Limits{MaxIntersections: 100}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("touch limit: %v", err)
	}
	if err := (Polygon{Outer: outer, Holes: holes}).Validate(nil); err != nil {
		t.Fatalf("touching holes: %v", err)
	}
	if s := Problem(200).String(); s != "Problem(200)" {
		t.Fatal(s)
	}
}

// TestValidateRandom compares Validate with the brute-force validator on
// random polygons on a small integer grid, where touches, shared edges
// and collinear overlaps are common.
func TestValidateRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	n := 3000 * geomStress
	if testing.Short() {
		n = 500
	}
	valid := 0
	for i := 0; i < n; i++ {
		mp := randomMulti(rng)
		err := mp.Validate(nil)
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Fatalf("%v: unexpected error %v", mp, err)
		}
		if (err == nil) != bruteValid(mp) {
			t.Fatalf("%v: Validate says %v, brute force says valid=%v", mp, err, bruteValid(mp))
		}
		if err == nil {
			valid++
		}
	}
	if valid < n/10 || valid > n*9/10 {
		t.Errorf("only %d of %d random inputs valid; generator needs tuning", valid, n)
	}
}

func randomMulti(rng *rand.Rand) MultiPolygon {
	np := 1 + rng.IntN(3)
	if rng.IntN(2) == 0 {
		np = 1
	}
	var mp MultiPolygon
	for range np {
		x0, y0 := float64(rng.IntN(6)), float64(rng.IntN(6))
		w, h := float64(2+rng.IntN(8)), float64(2+rng.IntN(8))
		p := Polygon{Outer: randomStar(rng, x0, y0, w, h)}
		for range rng.IntN(3) {
			hx, hy := x0+float64(rng.IntN(int(w))), y0+float64(rng.IntN(int(h)))
			p.Holes = append(p.Holes, randomStar(rng, hx, hy, float64(1+rng.IntN(3)), float64(1+rng.IntN(3))).Reverse())
		}
		mp = append(mp, p)
	}
	return mp
}

// randomStar returns a ring in the box at (x, y) of size w×h, usually
// simple and counter-clockwise: a box, a triangle or points around the
// centre sorted by angle.
func randomStar(rng *rand.Rand, x, y, w, h float64) Ring {
	switch rng.IntN(4) {
	case 0:
		return sq(x, y, x+w, y+h)
	case 1:
		return Ring{{x, y}, {x + w, y + float64(rng.IntN(int(h)+1))}, {x + float64(rng.IntN(int(w)+1)), y + h}}
	}
	cx, cy := x+w/2, y+h/2
	n := 3 + rng.IntN(6)
	type ap struct {
		a float64
		p Point
	}
	var ps []ap
	for range n {
		p := Pt(x+float64(rng.IntN(int(w)+1)), y+float64(rng.IntN(int(h)+1)))
		ps = append(ps, ap{math.Atan2(p.Y-cy, p.X-cx), p})
	}
	for i := 1; i < len(ps); i++ {
		for j := i; j > 0 && ps[j].a < ps[j-1].a; j-- {
			ps[j], ps[j-1] = ps[j-1], ps[j]
		}
	}
	r := make(Ring, len(ps))
	for i := range ps {
		r[i] = ps[i].p
	}
	return r
}

// bruteValid is an O(n²) validity check written independently of
// Validate: every pair of edges is tested with rational arithmetic.
func bruteValid(mp MultiPolygon) bool {
	type bring struct {
		pts  []Point
		poly int
		hole bool
	}
	var rings []bring
	for pi, p := range mp {
		if len(p.Outer) == 0 && len(p.Holes) == 0 {
			continue
		}
		for k := -1; k < len(p.Holes); k++ {
			r := p.Outer
			if k >= 0 {
				r = p.Holes[k]
			}
			var pts []Point
			for _, q := range r {
				if !q.IsFinite() {
					return false
				}
				if len(pts) == 0 || pts[len(pts)-1] != q {
					pts = append(pts, q)
				}
			}
			for len(pts) > 1 && pts[len(pts)-1] == pts[0] {
				pts = pts[:len(pts)-1]
			}
			if len(pts) < 3 || bruteArea(pts).Sign() == 0 {
				return false
			}
			rings = append(rings, bring{pts, pi, k >= 0})
		}
	}
	type bedge struct {
		r, i int
		a, b Point
	}
	var edges []bedge
	for ri, r := range rings {
		for i := range r.pts {
			edges = append(edges, bedge{ri, i, r.pts[i], r.pts[(i+1)%len(r.pts)]})
		}
	}
	touch := map[Point]bool{}
	for x := range edges {
		for y := x + 1; y < len(edges); y++ {
			e, f := edges[x], edges[y]
			n := len(rings[e.r].pts)
			if e.r == f.r && ((e.i+1)%n == f.i || (f.i+1)%n == e.i) {
				// Adjacent edges: only a spike is wrong.
				p, s, q := e.a, e.b, f.b
				if (f.i+1)%n == e.i {
					p, s, q = f.a, f.b, e.b
				}
				if geomOrientRat(p, s, q) == 0 && bruteDot(p.Sub(s), q.Sub(s)) > 0 {
					return false
				}
				continue
			}
			if !geomBruteMeet(Segment{e.a, e.b}, Segment{f.a, f.b}) {
				continue
			}
			if e.r == f.r {
				return false
			}
			o1, o2 := geomOrientRat(e.a, e.b, f.a), geomOrientRat(e.a, e.b, f.b)
			if o1 == 0 && o2 == 0 {
				// Collinear: wrong if they share a piece of positive length.
				ex, fx := [2]float64{e.a.X, e.b.X}, [2]float64{f.a.X, f.b.X}
				if e.a.X == e.b.X {
					ex, fx = [2]float64{e.a.Y, e.b.Y}, [2]float64{f.a.Y, f.b.Y}
				}
				if math.Min(math.Max(ex[0], ex[1]), math.Max(fx[0], fx[1])) > math.Max(math.Min(ex[0], ex[1]), math.Min(fx[0], fx[1])) {
					return false
				}
			}
			o3, o4 := geomOrientRat(f.a, f.b, e.a), geomOrientRat(f.a, f.b, e.b)
			if o1*o2 < 0 && o3*o4 < 0 {
				return false
			}
			for _, p := range []Point{e.a, e.b, f.a, f.b} {
				if (Segment{e.a, e.b}).Contains(p) && (Segment{f.a, f.b}).Contains(p) {
					touch[p] = true
				}
			}
		}
	}
	// At each touch point, no two rings may cross, and the touch graph
	// of each polygon must have no cycle.
	passage := func(r []Point, p Point) (u, w Point, ok bool) {
		n := len(r)
		for i := range r {
			if r[i] == p {
				return r[(i+n-1)%n], r[(i+1)%n], true
			}
		}
		for i := range r {
			if (Segment{r[i], r[(i+1)%n]}).Contains(p) {
				return r[i], r[(i+1)%n], true
			}
		}
		return Point{}, Point{}, false
	}
	adj := map[any][]any{}
	for p := range touch {
		type pass struct {
			r    int
			u, w Point
		}
		var ps []pass
		for ri, r := range rings {
			if u, w, ok := passage(r.pts, p); ok {
				ps = append(ps, pass{ri, u, w})
			}
		}
		for i := range ps {
			for j := range ps {
				if i == j {
					continue
				}
				s := ps[j]
				ccw := bruteArea(rings[s.r].pts).Sign() > 0
				if bruteCone(s.u, p, s.w, ps[i].u, ccw) != bruteCone(s.u, p, s.w, ps[i].w, ccw) {
					return false
				}
			}
			adj[ps[i].r] = append(adj[ps[i].r], touchNode{p})
			adj[touchNode{p}] = append(adj[touchNode{p}], ps[i].r)
		}
	}
	// Cycle search per polygon (only edges between rings of the same
	// polygon count: drop ring nodes of other polygons).
	for pi := range mp {
		seen := map[any]bool{}
		var dfs func(n, from any) bool
		dfs = func(n, from any) bool {
			seen[n] = true
			usedFrom := false
			for _, m := range adj[n] {
				if r, ok := m.(int); ok && rings[r].poly != pi {
					continue
				}
				if m == from && !usedFrom {
					usedFrom = true
					continue
				}
				if seen[m] || dfs(m, n) {
					return true
				}
			}
			return false
		}
		for ri, r := range rings {
			if r.poly == pi && !seen[ri] && dfs(ri, nil) {
				return false
			}
		}
	}
	// Orientation.
	for _, r := range rings {
		if (bruteArea(r.pts).Sign() > 0) == r.hole {
			return false
		}
	}
	// inside reports whether ring a lies inside the region of ring b.
	inside := func(a, b []Point) bool {
		for _, p := range a {
			switch Ring(b).Locate(p) {
			case Inside:
				return true
			case Outside:
				return false
			}
		}
		u, w, _ := passage(b, a[0])
		return bruteCone(u, a[0], w, a[1], bruteArea(b).Sign() > 0)
	}
	outerOf := map[int]int{}
	for ri, r := range rings {
		if !r.hole {
			outerOf[r.poly] = ri
		}
	}
	for ri, r := range rings {
		if !r.hole {
			continue
		}
		if !inside(r.pts, rings[outerOf[r.poly]].pts) {
			return false
		}
		for rj, s := range rings {
			if rj != ri && s.hole && s.poly == r.poly && inside(r.pts, s.pts) {
				return false
			}
		}
	}
	for ri, r := range rings {
		for rj, s := range rings {
			if r.hole || s.hole || ri == rj || !inside(r.pts, s.pts) {
				continue
			}
			covered := false
			for _, h := range rings {
				if h.hole && h.poly == s.poly && inside(r.pts, h.pts) {
					covered = true
				}
			}
			if !covered {
				return false
			}
		}
	}
	return true
}

type touchNode struct{ p Point }

// bruteCone reports whether the direction q−p points into the region of
// a ring that passes u → p → w (ccw: the ring turns counter-clockwise).
func bruteCone(u, p, w, q Point, ccw bool) bool {
	if !ccw {
		u, w = w, u
	}
	l1, l2 := geomOrientRat(u, p, q) > 0, geomOrientRat(p, w, q) > 0
	switch geomOrientRat(u, p, w) {
	case 1:
		return l1 && l2
	case -1:
		return l1 || l2
	}
	return l1
}

func bruteArea(pts []Point) *big.Rat {
	s := new(big.Rat)
	for i := range pts {
		a, b := pts[i], pts[(i+1)%len(pts)]
		l := new(big.Rat).Mul(geomRat(a.X), geomRat(b.Y))
		s.Add(s, l.Sub(l, new(big.Rat).Mul(geomRat(a.Y), geomRat(b.X))))
	}
	return s
}

func bruteDot(a, b Point) int {
	l := new(big.Rat).Mul(geomRat(a.X), geomRat(b.X))
	return l.Add(l, new(big.Rat).Mul(geomRat(a.Y), geomRat(b.Y))).Sign()
}

func FuzzValidate(f *testing.F) {
	f.Add([]byte{0, 0, 4, 0, 4, 4, 0, 4})
	f.Add([]byte{0, 0, 4, 0, 4, 4, 0, 4, 0xff, 1, 1, 1, 2, 2, 2, 2, 1})
	f.Add([]byte{0, 0, 2, 2, 2, 0, 0, 2})
	f.Add([]byte{0, 0, 8, 0, 8, 8, 0, 8, 0xff, 0, 4, 4, 3, 8, 4, 4, 5})
	f.Fuzz(func(t *testing.T, data []byte) {
		mp := fuzzMulti(data)
		if len(mp) > 4 || len(mp.Rings()) > 8 {
			return
		}
		err := mp.Validate(&Limits{MaxWork: 1 << 16})
		if errors.Is(err, ErrTooLarge) {
			return
		}
		if err != nil && !errors.Is(err, ErrInvalid) && !errors.Is(err, ErrNonFinite) {
			t.Fatalf("unexpected error %v", err)
		}
		if want := bruteValid(mp); (err == nil) != want {
			t.Fatalf("%v: Validate says %v, brute force says valid=%v", mp, err, want)
		}
	})
}

// fuzzMulti decodes data as polygons: 0xff bytes split the input into
// rings, rings after the first are holes, and 0xff 0xff starts a new
// polygon.
func fuzzMulti(data []byte) MultiPolygon {
	var mp MultiPolygon
	cur := Polygon{}
	var ring []byte
	flush := func() {
		r := Ring(geomFuzzPoints(ring))
		ring = nil
		if cur.Outer == nil {
			cur.Outer = r
		} else {
			cur.Holes = append(cur.Holes, r)
		}
	}
	for i := 0; i < len(data); i++ {
		if data[i] == 0xff {
			flush()
			if i+1 < len(data) && data[i+1] == 0xff {
				mp = append(mp, cur)
				cur = Polygon{}
				i++
			}
			continue
		}
		ring = append(ring, data[i])
	}
	flush()
	return append(mp, cur)
}

// geomStress multiplies the iteration counts of the random tests; set
// it higher by hand to soak the code.
var geomStress = 1

// geomStarRing returns a simple star-shaped ring of n vertices.
func geomStarRing(rng *rand.Rand, n int, r float64) Ring {
	ring := make(Ring, n)
	for i := range ring {
		a := 2 * math.Pi * float64(i) / float64(n)
		rr := r * (0.8 + 0.2*rng.Float64())
		ring[i] = Pt(math.Round(rr*math.Cos(a)), math.Round(rr*math.Sin(a)))
	}
	return ring
}

func BenchmarkValidate100k(b *testing.B) {
	p := Polygon{Outer: geomStarRing(rand.New(rand.NewPCG(1, 1)), 100000, 1e7)}
	if err := p.Validate(nil); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for range b.N {
		_ = p.Validate(nil)
	}
}
