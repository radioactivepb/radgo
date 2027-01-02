package geom

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// checkCover checks that tris is an exact triangulation of p with p's
// vertices.
//
// The proof it relies on: every triangle turns counter-clockwise, and
// after cancelling each edge against the same edge in the other direction
// exactly p's own boundary is left. Then the winding numbers of the
// triangles around any point add up to p's, which is 1 inside and 0
// outside, so just one triangle covers each point inside and none covers
// a point outside. The edges are compared whole, so there are no
// T-junctions either.
//
// With touching false the caller promises that no vertex of p lies inside
// an edge of p, and turns are decided with Orient instead of big.Rat,
// which makes the check fast enough for large p.
func checkCover(p Polygon, pts []Point, tris [][3]int, touching bool) error {
	var want []Point
	first := map[Point]int{}
	h, n := 0, 0
	for _, r := range (MultiPolygon{p}).Rings() {
		want = append(want, r...)
		d, _ := dedupeRing(r)
		n += len(d)
		h++
	}
	h--
	if !slices.Equal(pts, want) {
		return fmt.Errorf("pts are not p's vertices in order")
	}
	for i, q := range pts {
		if _, ok := first[q]; !ok {
			first[q] = i
		}
	}
	if len(tris) > max(n+2*h-2, 0) {
		return fmt.Errorf("%d triangles for %d vertices and %d holes", len(tris), n, h)
	}
	left := map[[2]Point]bool{} // edges without a partner
	corner := map[Point]bool{}
	for _, tri := range tris {
		for k, i := range tri {
			if i < 0 || i >= len(pts) || first[pts[i]] != i {
				return fmt.Errorf("triangle %v: bad index %d", tri, i)
			}
			a, b := pts[i], pts[tri[(k+1)%3]]
			corner[a] = true
			if left[[2]Point{a, b}] {
				return fmt.Errorf("two triangles on one side of %v-%v", a, b)
			}
			if left[[2]Point{b, a}] {
				delete(left, [2]Point{b, a})
			} else {
				left[[2]Point{a, b}] = true
			}
		}
		a, b, c := pts[tri[0]], pts[tri[1]], pts[tri[2]]
		if touching && geomOrientRat(a, b, c) <= 0 || !touching && Orient(a, b, c) != CounterClockwise {
			return fmt.Errorf("triangle %v is not counter-clockwise", tri)
		}
	}
	if len(corner) != len(first) {
		return fmt.Errorf("triangles use %d of %d points", len(corner), len(first))
	}
	for _, r := range (MultiPolygon{p}).Rings() {
		r, _ := dedupeRing(r)
		for i, a := range r {
			b := r[(i+1)%len(r)]
			on := []Point{a}
			if touching {
				for q := range first {
					if q != a && q != b && geomOrientRat(a, b, q) == 0 && inBox(a, b, q) {
						on = append(on, q)
					}
				}
			}
			on = append(on, b)
			slices.SortFunc(on, lexCmp)
			if lexLess(b, a) {
				slices.Reverse(on)
			}
			for k := 1; k < len(on); k++ {
				e := [2]Point{on[k-1], on[k]}
				if !left[e] {
					return fmt.Errorf("no triangle on edge %v-%v", e[0], e[1])
				}
				delete(left, e)
			}
		}
	}
	for e := range left {
		return fmt.Errorf("edge %v-%v has a triangle on one side only", e[0], e[1])
	}
	return nil
}

// checkBrute checks the same as checkCover another way: the exact areas
// add up, no two triangles overlap, and at sample points the triangles
// agree with Polygon.Locate.
func checkBrute(p Polygon, pts []Point, tris [][3]int, rng *rand.Rand) error {
	area := new(big.Rat)
	for _, tri := range tris {
		area.Add(area, bruteArea([]Point{pts[tri[0]], pts[tri[1]], pts[tri[2]]}))
	}
	for _, r := range (MultiPolygon{p}).Rings() {
		if len(r) > 0 {
			area.Sub(area, bruteArea(r)) // a hole's is negative
		}
	}
	if area.Sign() != 0 {
		return fmt.Errorf("area is off by %v", area)
	}
	// Two triangles do not overlap when a side of one has the other on
	// its right.
	apart := func(s, t [3]int) bool {
		for k := range 3 {
			a, b := pts[s[k]], pts[s[(k+1)%3]]
			if geomOrientRat(a, b, pts[t[0]]) <= 0 && geomOrientRat(a, b, pts[t[1]]) <= 0 && geomOrientRat(a, b, pts[t[2]]) <= 0 {
				return true
			}
		}
		return false
	}
	for i, s := range tris {
		for _, t := range tris[:i] {
			if !apart(s, t) && !apart(t, s) {
				return fmt.Errorf("triangles %v and %v overlap", s, t)
			}
		}
	}
	box := p.Bounds()
	for range 20 {
		q := Pt(box.Min.X+rng.Float64()*box.Dx(), box.Min.Y+rng.Float64()*box.Dy())
		in, on := 0, false
		for _, t := range tris {
			switch (Ring{pts[t[0]], pts[t[1]], pts[t[2]]}).Locate(q) {
			case Inside:
				in++
			case Boundary:
				on = true
			}
		}
		if loc := p.Locate(q); !on && (in > 1 || (in == 1) != (loc == Inside)) {
			return fmt.Errorf("%v is %v, and in %d triangles", q, loc, in)
		}
	}
	return nil
}

// tryTriangulate triangulates p and checks the result, or that the error
// is Validate's.
func tryTriangulate(p Polygon, rng *rand.Rand) (valid bool, err error) {
	pts, tris, err := p.Triangulate(nil)
	verr := p.Validate(nil)
	if err != nil || verr != nil {
		var ie, ve *InputError
		if !errors.As(err, &ie) || !errors.As(verr, &ve) || pts != nil || tris != nil {
			return false, fmt.Errorf("error %v (Validate: %v)", err, verr)
		}
		c := *ve
		c.Op = "Triangulate"
		if *ie != c && ie.Err != ErrNonFinite {
			return false, fmt.Errorf("error %v, but Validate says %v", err, verr)
		}
		return false, nil
	}
	if err := checkCover(p, pts, tris, true); err != nil {
		return true, err
	}
	return true, checkBrute(p, pts, tris, rng)
}

func TestTriangulateCases(t *testing.T) {
	cw := func(r Ring) Ring { return r.Reverse() }
	big10 := sq(0, 0, 10, 10)
	cases := []struct {
		name string
		p    Polygon
		want int // triangles, -1 for an invalid polygon
	}{
		{"empty", Polygon{}, 0},
		{"triangle", Polygon{Outer: Ring{{0, 0}, {1, 0}, {0, 1}}}, 1},
		{"square", Polygon{Outer: big10}, 2},
		{"closed and repeated", Polygon{Outer: Ring{{0, 0}, {0, 0}, {1, 0}, {1, 0}, {1, 1}, {0, 0}}}, 1},
		{"collinear runs", Polygon{Outer: Ring{{0, 0}, {1, 0}, {2, 0}, {3, 0}, {3, 1}, {3, 2}, {3, 3}, {2, 2}, {1, 1}}}, 7},
		{"needle", Polygon{Outer: Ring{{0, 0}, {5, 1}, {1e9, 1.5}, {5, 2}, {0, 3}}}, 3},
		{"needle left", Polygon{Outer: Ring{{0, 0}, {0, 3}, {-5, 2}, {-1e9, 1.5}, {-5, 1}}}, 3},
		{"chevron", Polygon{Outer: Ring{{0, 0}, {4, 3}, {0, 6}, {1, 3}}}, 2},
		{"merge", Polygon{Outer: Ring{{0, 0}, {6, 0}, {6, 6}, {0, 6}, {3, 3}}}, 3},
		{"split", Polygon{Outer: Ring{{0, 0}, {6, 0}, {3, 3}, {6, 6}, {0, 6}}}, 3},
		{"hole", Polygon{big10, []Ring{cw(sq(2, 2, 4, 4))}}, 8},
		{"holes in a row", Polygon{big10, []Ring{cw(sq(2, 2, 4, 4)), cw(sq(5, 2, 7, 4)), cw(sq(8, 2, 9, 4))}}, 20},
		{"hole touching a side", Polygon{big10, []Ring{cw(Ring{{5, 0}, {6, 2}, {4, 2}})}}, 6},
		{"hole touching the left side", Polygon{big10, []Ring{cw(Ring{{0, 5}, {2, 4}, {2, 6}})}}, 6},
		{"hole touching a corner", Polygon{big10, []Ring{cw(Ring{{0, 0}, {2, 1}, {1, 2}})}}, 5},
		{"holes touching", Polygon{big10, []Ring{cw(sq(1, 1, 3, 3)), cw(sq(3, 3, 5, 5))}}, 12},
		{"holes touching at one point", Polygon{big10, []Ring{
			cw(Ring{{5, 0}, {7, 2}, {6, 3}}), cw(Ring{{5, 0}, {4, 3}, {3, 2}})}}, 9},
		{"two holes meeting on the right", Polygon{big10, []Ring{
			{{5, 5}, {2, 7}, {3, 8}}, {{5, 5}, {3, 2}, {2, 3}}}}, 10},
		{"negative zero", Polygon{Outer: Ring{{math.Copysign(0, -1), 0}, {1, 0}, {1, 1}, {0, 0}}}, 1},

		{"spike", Polygon{Outer: Ring{{0, 0}, {4, 0}, {6, 0}, {4, 0}, {4, 4}}}, -1},
		{"bowtie", Polygon{Outer: Ring{{0, 0}, {2, 2}, {2, 0}, {0, 2}}}, -1},
		{"clockwise", Polygon{Outer: cw(big10)}, -1},
		{"hole outside", Polygon{big10, []Ring{cw(sq(12, 2, 14, 4))}}, -1},
		{"hole touching twice", Polygon{big10, []Ring{cw(Ring{{0, 5}, {5, 4}, {10, 5}, {5, 6}})}}, -1},
		{"NaN", Polygon{Outer: Ring{{0, 0}, {1, 0}, {math.NaN(), 1}}}, -1},
	}
	rng := rand.New(rand.NewPCG(89, 1))
	for _, c := range cases {
		for turn := range 4 {
			valid, err := tryTriangulate(c.p, rng)
			if err != nil || valid != (c.want >= 0) {
				t.Errorf("%s, turned %d times: valid %v, %v", c.name, turn, valid, err)
				break
			}
			if _, tris, _ := c.p.Triangulate(nil); valid && len(tris) != c.want {
				t.Errorf("%s, turned %d times: %d triangles, want %d", c.name, turn, len(tris), c.want)
			}
			c.p = c.p.Transform(Affine{A: 0, B: 1, C: -1, D: 0})
		}
	}
}

// cellPolygons returns valid polygons with whole-number vertices: parts
// of a grid of w by h cells, where next gives what each cell is filled
// with: nothing, a half (four ways) or everything. Holes that touch the
// outer ring and each other at points are common.
func cellPolygons(t testing.TB, w, h int, next func() int) MultiPolygon {
	var rs RingSet
	for y := range h {
		for x := range w {
			s := sq(float64(x), float64(y), float64(x+1), float64(y+1))
			switch k := next() % 16; {
			case k < 4:
				rs.Rings = append(rs.Rings, slices.Delete(s, k, k+1))
			case k > 5:
				rs.Rings = append(rs.Rings, s)
			}
		}
	}
	mp, err := Clean(rs, &BoolOptions{Grid: 1})
	if err != nil {
		t.Fatal(err)
	}
	return mp
}

// roughen returns the same region written another way: whole-number points
// added on the sides, vertices repeated and rings started elsewhere.
func roughen(rng *rand.Rand, p Polygon) Polygon {
	ring := func(r Ring) Ring {
		var out Ring
		for i, a := range r {
			b := r[(i+1)%len(r)]
			n := int(max(math.Abs(b.X-a.X), math.Abs(b.Y-a.Y)))
			for k := range n {
				q := a.Lerp(b, float64(k)/float64(n))
				if k > 0 && (q.X != math.Round(q.X) || q.Y != math.Round(q.Y) || rng.IntN(2) == 0) {
					continue
				}
				out = append(out, q)
				for rng.IntN(8) == 0 {
					out = append(out, q)
				}
			}
		}
		k := rng.IntN(len(out))
		return append(out[k:len(out):len(out)], out[:k]...)
	}
	out := Polygon{Outer: ring(p.Outer)}
	for _, h := range p.Holes {
		out.Holes = append(out.Holes, ring(h))
	}
	rng.Shuffle(len(out.Holes), func(i, j int) { out.Holes[i], out.Holes[j] = out.Holes[j], out.Holes[i] })
	return out
}

func TestTriangulateRandom(t *testing.T) {
	rng := rand.New(rand.NewPCG(89, 2))
	n := 150 * geomStress
	if testing.Short() || testutil.RaceEnabled {
		n = 40
	}
	// Exact maps of small whole numbers: turned, sheared, mirrored, and
	// scaled to where float64 products overflow or vanish.
	maps := []Affine{
		{1, 0, 0, 1, 0, 0}, {0, 1, -1, 0, 0, 0}, {1, 0, 3, 1, 0, 0}, {2, 1, -1, 3, 5, 5},
		{-1, 0, 0, 1, 0, 0}, {0x1p1000, 0, 0, 0x1p1000, 0, 0}, {0x1p-1060, 0, 0, 0x1p-1060, 0, 0},
		{1, 0, 0, 0x1p-600, 0, 0}, {0x1p-20, 0, 0, 0x1p-20, 1, 1},
	}
	kinds := map[string]int{}
	try := func(kind string, p Polygon) {
		valid, err := tryTriangulate(p, rng)
		if err != nil {
			t.Fatalf("%s: %#v: %v", kind, p, err)
		}
		if valid {
			kinds[kind]++
			if len(p.Holes) > 1 {
				kinds[kind+" with holes"]++
			}
		} else {
			kinds[kind+" invalid"]++
		}
	}
	for i := range n {
		w, h := 1+rng.IntN(7), 1+rng.IntN(7)
		for _, p := range cellPolygons(t, w, h, func() int { return rng.IntN(1 << 20) }) {
			try("cells", roughen(rng, p).Transform(maps[i%len(maps)]))
		}
		mp, err := Clean(randomRingSet(rng, 4+rng.IntN(12), i%2 == 0), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range mp {
			try("clean", p)
		}
		big, small := MultiPolygon{{Outer: randomStar(rng, 0, 0, 40, 40)}}, []Polygon{}
		for range 12 {
			small = append(small, Polygon{Outer: randomStar(rng, float64(rng.IntN(36)), float64(rng.IntN(36)), 6, 6)})
		}
		cut, err := UnionAll(small, nil)
		if err != nil {
			t.Fatal(err)
		}
		if mp, err = Difference(big, cut, nil); err != nil {
			t.Fatal(err)
		}
		for _, p := range mp {
			try("cut", p)
		}
		for _, p := range randomMulti(rng) {
			try("star", p)
			// Coordinates that share no grid: touches become near misses.
			s, c := math.Sincos(rng.Float64() * 7)
			try("turned", p.Transform(Affine{c, s, -s, c, 0.1, 0.1}))
		}
	}
	for _, k := range []string{"cells with holes", "clean", "cut with holes", "star", "turned", "star invalid"} {
		if kinds[k] < n/20 {
			t.Errorf("only %d of kind %q in %d rounds: %v", kinds[k], k, n, kinds)
		}
	}
}

// The error is Validate's for limits too, and a run cut short at any point
// gives an error and nothing else.
func TestTriangulateLimits(t *testing.T) {
	p := Polygon{Outer: spikyRing(40, 1e-170), Holes: []Ring{spikyRing(30, 2e-171).Reverse()}}
	if _, _, err := p.Triangulate(&Limits{MaxVertices: 69}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxVertices: %v", err)
	}
	done := false
	for w := int64(1); !done; w += 97 {
		pts, tris, err := p.Triangulate(&Limits{MaxWork: w})
		switch {
		case err == nil:
			done = true
			if err := checkCover(p, pts, tris, true); err != nil {
				t.Errorf("MaxWork %d: %v", w, err)
			}
		case !errors.Is(err, ErrTooLarge) || pts != nil || tris != nil:
			t.Fatalf("MaxWork %d: %v, %d points, %d triangles", w, err, len(pts), len(tris))
		case w > 1<<20:
			t.Fatalf("still %v with MaxWork %d", err, w)
		}
	}
}

// Large polygons fit the default limits with room to spare, whatever their
// shape and direction.
func TestTriangulateLarge(t *testing.T) {
	const n = DefaultMaxVertices / 16
	lim := &Limits{MaxWork: DefaultMaxWork / 16}
	for _, u := range []Point{{1, 0}, {0, 1}, {0.8, 0.6}, {math.Sqrt2 / 2, math.Sqrt2 / 2}} {
		turn := func(x, y float64) Point { return Point{x*u.X - y*u.Y, x*u.Y + y*u.X} }
		var star, comb, back, bow Ring
		for i := range n {
			s, c := math.Sincos(2 * math.Pi * float64(i) / n)
			k := 1 + float64(i%2)
			star = append(star, turn(k*c, k*s))
		}
		for i := range n/4 - 1 {
			y := float64(i)
			comb = append(comb, turn(1e5, y), turn(1, y+0.3), turn(1, y+0.6), turn(1e5, y+0.9))
			back = append(back, turn(-1e5, -y), turn(-1, -y-0.3), turn(-1, -y-0.6), turn(-1e5, -y-0.9))
		}
		comb = append(comb, turn(0, n/4), turn(0, -1))
		back = append(back, turn(0, -n/4), turn(0, 1))
		for i := range n - 1 { // one long chain, seen only at the end
			x := 2*float64(i)/(n-2) - 1
			bow = append(bow, turn(x, x*x))
		}
		bow = append(bow, turn(0, -1e6))
		slices.Reverse(bow)
		sieve := Polygon{Outer: Ring{turn(-1, -1), turn(1024, -1), turn(1024, 1024), turn(-1, 1024)}}
		for i := range n / 4 {
			x, y := float64(i%128)*8, float64(i/128)*8
			sieve.Holes = append(sieve.Holes, Ring{turn(x, y), turn(x, y+2), turn(x+2, y+2), turn(x+2, y)})
		}
		for name, p := range map[string]Polygon{
			"star": {Outer: star}, "comb": {Outer: comb}, "back": {Outer: back}, "bow": {Outer: bow}, "sieve": sieve,
		} {
			pts, tris, err := p.Triangulate(lim)
			if err != nil {
				t.Errorf("%s at %v: %v", name, u, err)
				continue
			}
			if testing.Short() && u.X != 0.8 {
				continue
			}
			if err := checkCover(p, pts, tris, false); err != nil {
				t.Errorf("%s at %v: %v", name, u, err)
			}
		}
	}
}

// triangulateHash is the hash of the triangles of a fixed set of polygons,
// recorded on linux/amd64. Every platform must give the same ones.
const triangulateHash = 0xe044bbc2f4250761

func TestTriangulateHash(t *testing.T) {
	h := fnv.New64a()
	rng := rand.New(rand.NewPCG(2026, 89))
	for i := range 60 {
		mp := cellPolygons(t, 8, 8, func() int { return rng.IntN(1 << 20) })
		more, err := Clean(randomRingSet(rng, 10+i, true), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range append(mp, more...) {
			_, tris, err := p.Triangulate(nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, tri := range tris {
				for _, i := range tri {
					h.Write(binary.LittleEndian.AppendUint64(nil, uint64(i)))
				}
			}
			h.Write([]byte{'|'})
		}
	}
	if got := h.Sum64(); got != triangulateHash {
		t.Errorf("hash %#x, want %#x: triangles differ from the recorded ones", got, uint64(triangulateHash))
	}
}

func FuzzTriangulate(f *testing.F) {
	f.Add([]byte{0, 0, 0, 4, 0, 4, 4, 0, 4})
	f.Add([]byte{0, 0, 0, 8, 0, 8, 8, 0, 8, 0xff, 1, 1, 1, 2, 2, 2, 2, 1})
	f.Add([]byte{0, 0, 0, 8, 0, 8, 8, 0, 8, 0xff, 0, 4, 4, 5, 4, 3})
	f.Add([]byte{1, 4, 7, 7, 7, 7, 7, 9, 0, 7, 7, 1, 9, 7, 7, 7, 7, 7})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 2 || len(data) > 200 {
			return
		}
		rng := rand.New(rand.NewPCG(uint64(len(data)), 89))
		var mp MultiPolygon
		if data[0]%2 == 0 {
			// Any rings: nearly always invalid.
			mp = fuzzMulti(data[1:])
			if len(mp) > 4 || len(mp.Rings()) > 8 {
				return
			}
		} else {
			// Cells: always valid.
			cells := data[2:]
			w := 1 + int(data[1]%8)
			mp = cellPolygons(t, w, (len(cells)+w-1)/w, func() int {
				if len(cells) == 0 {
					return 9
				}
				c := cells[0]
				cells = cells[1:]
				return int(c)
			})
			for i, p := range mp {
				mp[i] = roughen(rng, p)
			}
		}
		for _, p := range mp {
			valid, err := tryTriangulate(p, rng)
			if err == nil && !valid && data[0]%2 != 0 {
				err = errors.New("invalid")
			}
			if err != nil {
				t.Fatalf("%#v: %v", p, err)
			}
		}
	})
}

func BenchmarkTriangulate100k(b *testing.B) {
	p := Polygon{Outer: geomStarRing(rand.New(rand.NewPCG(1, 1)), 100000, 1e7)}
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := p.Triangulate(nil); err != nil {
			b.Fatal(err)
		}
	}
}
