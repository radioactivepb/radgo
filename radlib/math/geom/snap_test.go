package geom

import (
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestChooseGrid(t *testing.T) {
	for _, c := range []struct{ m, user, want float64 }{
		{0, 0, 1},
		{1, 0, 0x1p-50},
		{1.5, 0, 0x1p-49},
		{2, 0, 0x1p-49},
		{1 << 50, 0, 1},
		{1<<50 + 1, 0, 2},
		{1e-320, 0, 0x1p-1074},
		{0x1p1023, 0, 0x1p973},
		{100, 1, 1},
		{100, 1e-6, 0x1p-20},
		{100, 3, 2},
	} {
		got, err := chooseGrid("test", c.m, c.user)
		if err != nil || got != c.want {
			t.Errorf("chooseGrid(%v, %v) = %v, %v; want %v", c.m, c.user, got, err, c.want)
		}
		if err == nil && c.m/got > gridMax {
			t.Errorf("chooseGrid(%v, %v) = %v: range %v", c.m, c.user, got, c.m/got)
		}
	}
	if _, err := chooseGrid("test", 1<<51, 1); !errors.Is(err, ErrRange) {
		t.Errorf("out of range: %v", err)
	}
	if _, err := chooseGrid("test", math.MaxFloat64, 0); !errors.Is(err, ErrRange) {
		t.Errorf("huge coordinate: %v", err)
	}
	if _, err := chooseGrid("test", 1, -1); !errors.Is(err, ErrInvalid) {
		t.Errorf("negative grid: %v", err)
	}
	if _, err := chooseGrid("test", 1, math.Inf(1)); !errors.Is(err, ErrNonFinite) {
		t.Errorf("infinite grid: %v", err)
	}
}

// randGridCoord returns a grid coordinate, often small and sometimes near
// the 2^50 limit, so that both the filters and the exact paths run.
func randGridCoord(rng *rand.Rand) float64 {
	switch rng.IntN(4) {
	case 0:
		return float64(rng.IntN(9) - 4)
	case 1:
		return float64(rng.Int64N(2<<50) - 1<<50)
	case 2:
		return float64(1<<50 - rng.Int64N(16))
	}
	return float64(rng.IntN(2001) - 1000)
}

func TestOrientG(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	half := func() float64 { return randGridCoord(rng) + 0.5*float64(rng.IntN(3)-1) }
	for range 20000 {
		a, b, c := Pt(half(), half()), Pt(half(), half()), Pt(half(), half())
		if rng.IntN(4) == 0 {
			// Collinear on purpose.
			k := float64(rng.IntN(5) - 2)
			c = Pt(a.X+k*(b.X-a.X), a.Y+k*(b.Y-a.Y))
			if math.Abs(c.X) > gridMax || math.Abs(c.Y) > gridMax {
				continue
			}
		}
		if got, want := int(orientG(a, b, c)), geomOrientRat(a, b, c); got != want {
			t.Fatalf("orientG(%v, %v, %v) = %d, want %d", a, b, c, got, want)
		}
	}
	for range 20000 {
		x := [4]int64{rng.Int64() >> rng.IntN(64), rng.Int64() >> rng.IntN(64), rng.Int64() >> rng.IntN(64), rng.Int64() >> rng.IntN(64)}
		for i := range x {
			if rng.IntN(2) == 0 {
				x[i] = -x[i]
			}
		}
		l := new(big.Int).Mul(big.NewInt(x[0]), big.NewInt(x[1]))
		l.Sub(l, new(big.Int).Mul(big.NewInt(x[2]), big.NewInt(x[3])))
		if got := mulCmp(x[0], x[1], x[2], x[3]); got != l.Sign() {
			t.Fatalf("mulCmp(%v) = %d, want %d", x, got, l.Sign())
		}
	}
}

func TestCrossPixel(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	n := 0
	for n < 20000 {
		p := func() Point { return Pt(randGridCoord(rng), randGridCoord(rng)) }
		a, b, c, d := p(), p(), p(), p()
		if rng.IntN(3) == 0 {
			// Nearly parallel: d close to c + (b − a).
			d = Pt(c.X+(b.X-a.X)+float64(rng.IntN(3)-1), c.Y+(b.Y-a.Y)+float64(rng.IntN(3)-1))
			if math.Abs(d.X) > gridMax || math.Abs(d.Y) > gridMax {
				continue
			}
		}
		if !properCrossG(a, b, c, d) {
			continue
		}
		n++
		got, want := crossPixel(a, b, c, d), crossPixelRat(a, b, c, d)
		if got != want || got != crossPixelExact(a, b, c, d) {
			t.Fatalf("crossPixel(%v, %v, %v, %v) = %v, want %v", a, b, c, d, got, want)
		}
	}
	// Crossings exactly on pixel boundaries near 2^50, where the filter
	// must give up and the exact path decide.
	fallbacks := 0
	for range 20000 {
		base := float64(1<<50-2000) - float64(rng.IntN(1000))
		hx, hy := rng.IntN(2) == 0, rng.IntN(2) == 0
		if !hx && !hy {
			hx = true
		}
		p := Pt(base+float64(rng.IntN(100)), base+float64(rng.IntN(100)))
		dir := func() Point {
			// Odd components on the half-integer axes, even on the others,
			// so that P ± (k+½)·d is a grid point.
			pick := func(half bool) float64 {
				v := float64(2*rng.IntN(20) - 20)
				if half {
					v++
				}
				return v
			}
			return Pt(pick(hx), pick(hy))
		}
		if hx {
			p.X += 0.5
		}
		if hy {
			p.Y += 0.5
		}
		d1, d2 := dir(), dir()
		k := func() float64 { return float64(rng.IntN(20)) + 0.5 }
		a, b := p.Sub(d1.Mul(k())), p.Add(d1.Mul(k()))
		c, d := p.Sub(d2.Mul(k())), p.Add(d2.Mul(k()))
		if !properCrossG(a, b, c, d) {
			continue
		}
		if _, ok := crossPixelFilter(a, b, c, d); !ok {
			fallbacks++
		}
		want := Pt(math.Floor(p.X+0.5), math.Floor(p.Y+0.5))
		if got := crossPixel(a, b, c, d); got != want || got != crossPixelRat(a, b, c, d) {
			t.Fatalf("crossPixel(%v, %v, %v, %v) = %v, want %v", a, b, c, d, got, want)
		}
	}
	if fallbacks == 0 {
		t.Fatal("the exact path never ran")
	}
}

// crossPixelRat computes the pixel of the crossing with big.Rat.
func crossPixelRat(a, b, c, d Point) Point {
	r := func(x float64) *big.Rat { return new(big.Rat).SetFloat64(x) }
	cross := func(x1, y1, x2, y2 *big.Rat) *big.Rat {
		l := new(big.Rat).Mul(x1, y2)
		return l.Sub(l, new(big.Rat).Mul(y1, x2))
	}
	sub := func(x, y float64) *big.Rat { return new(big.Rat).Sub(r(x), r(y)) }
	den := cross(sub(b.X, a.X), sub(b.Y, a.Y), sub(d.X, c.X), sub(d.Y, c.Y))
	num := cross(sub(c.X, a.X), sub(c.Y, a.Y), sub(d.X, c.X), sub(d.Y, c.Y))
	t := new(big.Rat).Quo(num, den)
	coord := func(o, e float64) float64 {
		v := new(big.Rat).Mul(t, sub(e, o))
		v.Add(v, r(o))
		v.Add(v, big.NewRat(1, 2))
		q := new(big.Int).Div(v.Num(), v.Denom()) // floor, Denom > 0
		f, _ := new(big.Float).SetInt(q).Float64()
		return f
	}
	return Pt(coord(a.X, b.X), coord(a.Y, b.Y))
}

// hitsPixelRat clips ab to the closed pixel square with big.Rat
// (Liang–Barsky) and checks the clipped piece against the half-open
// pixel.
func hitsPixelRat(a, b, c Point) bool {
	r := func(x float64) *big.Rat { return new(big.Rat).SetFloat64(x) }
	t0, t1 := big.NewRat(0, 1), big.NewRat(1, 1)
	half := big.NewRat(1, 2)
	clip := func(p, q, lo, hi float64) bool {
		// The coordinate along the segment is p + t(q−p); keep lo ≤ it ≤ hi.
		dq := new(big.Rat).Sub(r(q), r(p))
		l := new(big.Rat).Sub(r(lo), half)
		h := new(big.Rat).Add(r(hi), half)
		if dq.Sign() == 0 {
			return r(p).Cmp(l) >= 0 && r(p).Cmp(h) <= 0
		}
		ta := new(big.Rat).Quo(new(big.Rat).Sub(l, r(p)), dq)
		tb := new(big.Rat).Quo(new(big.Rat).Sub(h, r(p)), dq)
		if ta.Cmp(tb) > 0 {
			ta, tb = tb, ta
		}
		if ta.Cmp(t0) > 0 {
			t0 = ta
		}
		if tb.Cmp(t1) < 0 {
			t1 = tb
		}
		return t0.Cmp(t1) <= 0
	}
	if !clip(a.X, b.X, c.X, c.X) || !clip(a.Y, b.Y, c.Y, c.Y) {
		return false
	}
	at := func(t *big.Rat, p, q float64) *big.Rat {
		v := new(big.Rat).Mul(t, new(big.Rat).Sub(r(q), r(p)))
		return v.Add(v, r(p))
	}
	x1 := new(big.Rat).Add(r(c.X), half)
	y1 := new(big.Rat).Add(r(c.Y), half)
	if t0.Cmp(t1) == 0 {
		return at(t0, a.X, b.X).Cmp(x1) < 0 && at(t0, a.Y, b.Y).Cmp(y1) < 0
	}
	// A piece of positive length is outside the half-open pixel only if
	// it runs along the top or the right edge.
	onTop := a.Y == b.Y && r(a.Y).Cmp(y1) == 0
	onRight := a.X == b.X && r(a.X).Cmp(x1) == 0
	return !onTop && !onRight
}

func TestHitsPixel(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	hits := 0
	for range 50000 {
		v := func() float64 { return float64(rng.IntN(7) - 3) }
		a, b, c := Pt(v(), v()), Pt(v(), v()), Pt(v(), v())
		if rng.IntN(5) == 0 {
			s := float64(1<<50 - 4)
			a, b, c = a.Add(Pt(s, s)), b.Add(Pt(s, s)), c.Add(Pt(s, s))
		}
		if a == b {
			continue
		}
		got, want := hitsPixel(a, b, c), hitsPixelRat(a, b, c)
		if got != want {
			t.Fatalf("hitsPixel(%v, %v, %v) = %v, want %v", a, b, c, got, want)
		}
		if got {
			hits++
		}
	}
	if hits < 1000 {
		t.Fatalf("only %d hits", hits)
	}
}

// randomSegSoup returns the edges of a few random rings on a small grid
// (often degenerate), sometimes shifted near the 2^50 limit.
func randomSegSoup(rng *rand.Rand, size, rings int) []iseg {
	var segs []iseg
	off := 0.0
	if rng.IntN(4) == 0 {
		off = float64(1<<50) - float64(size+1)
	}
	for k := range rings {
		n := 2 + rng.IntN(8)
		r := make(Ring, n)
		for i := range r {
			r[i] = Pt(off+float64(rng.IntN(size)), off+float64(rng.IntN(size)))
		}
		for i := range r {
			segs = addEdge(segs, r[i], r[(i+1)%n], k%2)
		}
	}
	return segs
}

// checkArrangement verifies the snap-rounding invariants by brute force.
func checkArrangement(t *testing.T, in []iseg, fs []frag, dbg *snapDebug) {
	t.Helper()
	ends := map[Point]bool{}
	for _, f := range fs {
		if !lexLess(f.a, f.b) || f.d == [2]int32{} {
			t.Fatalf("bad fragment %+v", f)
		}
		ends[f.a], ends[f.b] = true, true
	}
	for i, f := range fs {
		for j := i + 1; j < len(fs); j++ {
			g := fs[j]
			if f.a == g.a && f.b == g.b {
				t.Fatalf("duplicate fragment %+v", f)
			}
			if properCrossG(f.a, f.b, g.a, g.b) {
				t.Fatalf("fragments cross: %+v %+v", f, g)
			}
		}
	}
	for p := range ends {
		for _, f := range fs {
			if p != f.a && p != f.b && onSegG(f.a, f.b, p) {
				t.Fatalf("end point %v inside fragment %+v", p, f)
			}
		}
	}
	// Each input's winding change is conserved at every vertex: the
	// fragments still form closed chains.
	flow := map[Point][2]int32{}
	for _, f := range fs {
		fa, fb := flow[f.a], flow[f.b]
		for k := range 2 {
			fa[k] -= f.d[k]
			fb[k] += f.d[k]
		}
		flow[f.a], flow[f.b] = fa, fb
	}
	for p, v := range flow {
		if v != [2]int32{} {
			t.Fatalf("flow at %v is %v", p, v)
		}
	}
	if dbg == nil {
		return
	}
	// The hot pixels are exactly the end points and the pixels of the
	// crossings, and each segment's path is exactly the hot pixels it
	// meets, in order along it; or, for a segment that does not move,
	// those with their centre on it. Checked with big.Rat.
	want := map[Point]bool{}
	for i, s := range in {
		want[s.a], want[s.b] = true, true
		for _, u := range in[i+1:] {
			if properCrossG(s.a, s.b, u.a, u.b) {
				want[crossPixelRat(s.a, s.b, u.a, u.b)] = true
			}
		}
	}
	if len(dbg.hot) != len(want) {
		t.Fatalf("%d hot pixels, want %d", len(dbg.hot), len(want))
	}
	for _, h := range dbg.hot {
		if !want[h] {
			t.Fatalf("hot pixel %v not expected", h)
		}
	}
	if len(dbg.paths) != len(in) {
		t.Fatalf("%d paths for %d segments", len(dbg.paths), len(in))
	}
	// A segment moves when it misses the centre of a pixel where it
	// crosses another, or where another segment that moves misses it.
	all := make([][]Point, len(in))
	moves := make([]bool, len(in))
	pulled := map[Point]bool{}
	for i, s := range in {
		for _, u := range in {
			if properCrossG(s.a, s.b, u.a, u.b) {
				if c := crossPixelRat(s.a, s.b, u.a, u.b); geomOrientRat(s.a, s.b, c) != 0 {
					pulled[c] = true
				}
			}
		}
		for _, h := range dbg.hot {
			if hitsPixelRat(s.a, s.b, h) {
				all[i] = append(all[i], h)
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for i, s := range in {
			for _, h := range all[i] {
				if !moves[i] && pulled[h] && geomOrientRat(s.a, s.b, h) != 0 {
					moves[i], changed = true, true
				}
			}
			for _, h := range all[i] {
				if moves[i] && !pulled[h] && geomOrientRat(s.a, s.b, h) != 0 {
					pulled[h], changed = true, true
				}
			}
		}
	}
	for i, s := range in {
		var path []Point
		for _, h := range all[i] {
			if moves[i] || geomOrientRat(s.a, s.b, h) == 0 {
				path = append(path, h)
			}
		}
		key := func(p Point) *big.Rat {
			v := new(big.Rat).Mul(geomRat(p.X), geomRat(s.b.X-s.a.X))
			return v.Add(v, new(big.Rat).Mul(geomRat(p.Y), geomRat(s.b.Y-s.a.Y)))
		}
		slices.SortFunc(path, func(x, y Point) int { return key(x).Cmp(key(y)) })
		if !slices.Equal(path, dbg.paths[i]) {
			t.Fatalf("segment %+v: path %v, want %v", s, dbg.paths[i], path)
		}
		if path[0] != s.a || path[len(path)-1] != s.b {
			t.Fatalf("segment %+v: path %v does not run end to end", s, path)
		}
	}
	// Rebuild the fragments from the paths: split each piece at every
	// hot centre on it, merge equal pieces, drop those that cancel.
	sum := map[[2]Point][2]int32{}
	for i, s := range in {
		path := dbg.paths[i]
		for k := 0; k+1 < len(path); k++ {
			p, q := path[k], path[k+1]
			pts := []Point{p, q}
			for _, h := range dbg.hot {
				if h != p && h != q && geomOrientRat(p, q, h) == 0 && inBox(p, q, h) {
					pts = append(pts, h)
				}
			}
			along := func(x Point) *big.Rat {
				v := new(big.Rat).Mul(geomRat(x.X-p.X), geomRat(q.X-p.X))
				return v.Add(v, new(big.Rat).Mul(geomRat(x.Y-p.Y), geomRat(q.Y-p.Y)))
			}
			slices.SortFunc(pts, func(x, y Point) int { return along(x).Cmp(along(y)) })
			for j := 0; j+1 < len(pts); j++ {
				u, v, d := pts[j], pts[j+1], s.d
				if lexLess(v, u) {
					u, v, d = v, u, [2]int32{-d[0], -d[1]}
				}
				e := sum[[2]Point{u, v}]
				sum[[2]Point{u, v}] = [2]int32{e[0] + d[0], e[1] + d[1]}
			}
		}
	}
	for k, d := range sum {
		if d == [2]int32{} {
			delete(sum, k)
		}
	}
	if len(sum) != len(fs) {
		t.Fatalf("%d fragments, want %d", len(fs), len(sum))
	}
	for _, f := range fs {
		if d, ok := sum[[2]Point{f.a, f.b}]; !ok || d != f.d {
			t.Fatalf("fragment %+v, want %v (present %v)", f, d, ok)
		}
	}
}

func TestSnapRound(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	n := 500 * geomStress
	if testing.Short() || testutil.RaceEnabled {
		n = 100
	}
	for range n {
		segs := randomSegSoup(rng, 3+rng.IntN(12), 1+rng.IntN(4))
		var dbg snapDebug
		fs, err := snapRound(append([]iseg(nil), segs...), Limits{}, newBudget("test", Limits{}), &dbg)
		if err != nil {
			t.Fatal(err)
		}
		checkArrangement(t, segs, fs, &dbg)
	}
}

func TestSnapRoundCases(t *testing.T) {
	ring := func(k int, pts ...Point) []iseg {
		var s []iseg
		for i := range pts {
			s = addEdge(s, pts[i], pts[(i+1)%len(pts)], k)
		}
		return s
	}
	// A star of lines through one point and many segments through one
	// pixel.
	var star []iseg
	for i := range 16 {
		a := float64(i) * math.Pi / 16
		p := Pt(math.Round(1000*math.Cos(a)), math.Round(1000*math.Sin(a)))
		star = append(star, ring(i%2, p, p.Neg(), Pt(p.X+1, p.Y))...)
	}
	var thin []iseg
	for i := range 20 {
		thin = append(thin, ring(0, Pt(0, float64(i)), Pt(1000, float64(i)+0.0+1), Pt(1000, float64(i)+2))...)
	}
	for name, segs := range map[string][]iseg{
		"star":  star,
		"thin":  thin,
		"empty": nil,
		"two squares": append(ring(0, Pt(0, 0), Pt(4, 0), Pt(4, 4), Pt(0, 4)),
			ring(1, Pt(2, 2), Pt(6, 2), Pt(6, 6), Pt(2, 6))...),
		"shared edge": append(ring(0, Pt(0, 0), Pt(4, 0), Pt(4, 4), Pt(0, 4)),
			ring(1, Pt(4, 0), Pt(8, 0), Pt(8, 4), Pt(4, 4))...),
	} {
		var dbg snapDebug
		fs, err := snapRound(append([]iseg(nil), segs...), Limits{}, newBudget("test", Limits{}), &dbg)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		checkArrangement(t, segs, fs, &dbg)
	}
	// A rounded crossing: (0,0)-(3,1) and (0,1)-(3,0) cross at (1.5, 0.5),
	// whose pixel is (2, 1) with half-open pixels.
	fs, err := snapRound(append(ring(0, Pt(0, 0), Pt(3, 1), Pt(3, 3)), ring(1, Pt(0, 1), Pt(3, 0), Pt(0, -3))...), Limits{}, newBudget("test", Limits{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range fs {
		found = found || f.a == Pt(2, 1) || f.b == Pt(2, 1)
	}
	if !found {
		t.Fatalf("crossing not snapped to (2, 1): %+v", fs)
	}
	// Limits.
	segs := randomSegSoup(rand.New(rand.NewPCG(1, 1)), 50, 40)
	if _, err := snapRound(segs, Limits{MaxIntersections: 3}, newBudget("test", Limits{}), nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("crossing limit: %v", err)
	}
	if _, err := snapRound(segs, Limits{}, newBudget("test", Limits{MaxWork: 100}), nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("work limit: %v", err)
	}
}

func TestToGrid(t *testing.T) {
	for _, c := range []struct{ v, want float64 }{
		{0.49999999999999994, 0}, {0.5, 1}, {-0.5, 0}, {-0.3, 0}, {-0.50000000000000011, -1},
		{2.5, 3}, {1<<50 - 0.5, 1 << 50}, {-(1 << 50), -(1 << 50)},
	} {
		got := toGrid(Pt(c.v, c.v), 1)
		if got.X != c.want || math.Signbit(got.X) != math.Signbit(c.want) {
			t.Errorf("toGrid(%v) = %v, want %v", c.v, got.X, c.want)
		}
	}
}

// The segment index finds every crossing pair, for segments of all
// lengths and directions.
func TestSegIndex(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	b := newBudget("test", Limits{MaxWork: 1 << 40})
	for trial := range 60 {
		var segs []iseg
		size := math.Ldexp(1, 5+trial%46)
		dir := Pt(rng.Float64()*2-1, rng.Float64()*2-1)
		for range 300 {
			p := Pt((rng.Float64()-0.5)*size, (rng.Float64()-0.5)*size)
			q := Pt((rng.Float64()-0.5)*size, (rng.Float64()-0.5)*size)
			if trial%3 > 0 { // nearly parallel, or short
				q = at(p, size*rng.Float64()/2, dir)
			}
			if trial%3 == 2 {
				q = Pt(p.X+float64(rng.IntN(9)-4), p.Y+float64(rng.IntN(9)-4))
			}
			segs = addEdge(segs, toGrid(p, 1), toGrid(q, 1), 0)
		}
		ix, err := newSegIndex(segs, b)
		if err != nil {
			t.Fatal(err)
		}
		for i, s := range segs {
			got := map[int32]bool{}
			if err := ix.search(int32(i), s.a, s.b, b, func(j int32) error {
				if got[j] || int(j) <= i {
					t.Fatalf("trial %d: segment %d finds %d twice or out of order", trial, i, j)
				}
				got[j] = true
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			for j := i + 1; j < len(segs); j++ {
				if properCrossG(s.a, s.b, segs[j].a, segs[j].b) && !got[int32(j)] {
					t.Fatalf("trial %d: %+v does not find %+v", trial, s, segs[j])
				}
			}
		}
	}
}
