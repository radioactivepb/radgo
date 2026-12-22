package geom

import (
	"fmt"
	"math"
	"math/big"
	"math/bits"
)

// The snapping engine works on grid coordinates: float64 values that are
// integers of magnitude at most 2^50 (gridMax). Pixel corners are those
// integers ± 1/2, and every difference of such values is exact in
// float64. The predicates below are exact for these values and need no
// math/big.

const gridMax = 1 << 50

// chooseGrid returns the snap step for input whose largest |coordinate|
// is m: the user's step rounded down to a power of two, or with user 0
// the smallest power of two g with m/g ≤ 2^50.
func chooseGrid(op string, m, user float64) (float64, error) {
	if m > 0x1p1023 {
		// 2^50 steps of the grid this needs would round to +Inf.
		return 0, fmt.Errorf("geom: %s: coordinates reach beyond 2^1023: %w", op, ErrRange)
	}
	if user != 0 {
		if !finite(user) {
			return 0, fmt.Errorf("geom: %s: grid %v: %w", op, user, ErrNonFinite)
		}
		if user < 0 {
			return 0, fmt.Errorf("geom: %s: grid %v is negative: %w", op, user, ErrInvalid)
		}
		if user > 0x1p1023 {
			return 0, fmt.Errorf("geom: %s: grid %v is above 2^1023: %w", op, user, ErrInvalid)
		}
		_, e := math.Frexp(user)
		g := math.Ldexp(1, e-1)
		if m/g > gridMax {
			return 0, fmt.Errorf("geom: %s: coordinate %v is more than 2^50 grid steps of %v: %w", op, m, g, ErrRange)
		}
		return g, nil
	}
	if m == 0 {
		return 1, nil
	}
	f, e := math.Frexp(m) // m = f·2^e, f in [0.5, 1)
	if f == 0.5 {
		e-- // m is a power of two: m ≤ 2^(e-1)
	}
	return math.Ldexp(1, max(e-50, -1074)), nil
}

// toGrid rounds p to grid units of step g: to the grid point whose
// half-open pixel holds p, the same rule as for crossings (floor(v+½)).
// v = p/g is exact (g is a power of two), and so is v − floor(v).
func toGrid(p Point, g float64) Point {
	round := func(v float64) float64 {
		r := math.Floor(v)
		if v-r >= 0.5 {
			r++
		}
		return r + 0 // never -0
	}
	return Point{round(p.X / g), round(p.Y / g)}
}

// fromGrid scales a grid point back. It is exact: an integer of at most
// 2^50 times a power of two.
func fromGrid(p Point, g float64) Point { return Point{p.X * g, p.Y * g} }

// mulCmp returns the sign of a·b − c·d for any int64 values, exactly.
func mulCmp(a, b, c, d int64) int {
	s1, s2 := sgn(a)*sgn(b), sgn(c)*sgn(d)
	if s1 != s2 {
		if s1 > s2 {
			return 1
		}
		return -1
	}
	if s1 == 0 {
		return 0
	}
	h1, l1 := bits.Mul64(uabs(a), uabs(b))
	h2, l2 := bits.Mul64(uabs(c), uabs(d))
	cmp := 0
	switch {
	case h1 > h2 || (h1 == h2 && l1 > l2):
		cmp = 1
	case h1 < h2 || (h1 == h2 && l1 < l2):
		cmp = -1
	}
	return s1 * cmp
}

func sgn(x int64) int {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

func uabs(x int64) uint64 {
	if x < 0 {
		return uint64(-x)
	}
	return uint64(x)
}

// orientG is [Orient] for grid points and pixel corners (multiples of
// 1/2 of magnitude at most 2^50 + 1/2): exact, without math/big.
func orientG(a, b, c Point) Orientation {
	x1, y1 := int64(2*(b.X-a.X)), int64(2*(b.Y-a.Y))
	x2, y2 := int64(2*(c.X-a.X)), int64(2*(c.Y-a.Y))
	return Orientation(mulCmp(x1, y2, y1, x2))
}

// dotCmpG returns the sign of (p−q)·d for grid points p, q and a grid
// direction d: which of p and q comes first along d.
func dotCmpG(p, q, d Point) int {
	ex, ey := int64(p.X-q.X), int64(p.Y-q.Y)
	return mulCmp(ex, int64(d.X), -ey, int64(d.Y))
}

// onSegG reports whether grid point p lies on the closed segment ab.
func onSegG(a, b, p Point) bool {
	return orientG(a, b, p) == Collinear && inBox(a, b, p)
}

// meetG reports whether the closed segments ab and cd (grid points or
// pixel corners) have a point in common.
func meetG(a, b, c, d Point) bool {
	o1, o2 := orientG(a, b, c), orientG(a, b, d)
	if o1 != Collinear && o1 == o2 {
		return false
	}
	o3, o4 := orientG(c, d, a), orientG(c, d, b)
	if o3 != Collinear && o3 == o4 {
		return false
	}
	if o1 == Collinear && o2 == Collinear {
		return max(a.X, b.X) >= min(c.X, d.X) && max(c.X, d.X) >= min(a.X, b.X) &&
			max(a.Y, b.Y) >= min(c.Y, d.Y) && max(c.Y, d.Y) >= min(a.Y, b.Y)
	}
	return true
}

// farFromLine reports, from a float64 estimate with an error bound,
// that grid point c is certainly further than k·(|dx|+|dy|) from the
// line through ab in cross-product units, |(b−a)×(c−a)|. With k = ½ the
// line misses c's closed pixel; with k = 1 c is more than √2/2 from it.
// false means "maybe not".
func farFromLine(a, b, c Point, k float64) bool {
	dx, dy := b.X-a.X, b.Y-a.Y
	ex, ey := c.X-a.X, c.Y-a.Y
	p, q := float64(dx*ey), float64(dy*ex)
	cr := p - q
	return math.Abs(cr)-4*epsilon*(math.Abs(p)+math.Abs(q)) > k*(math.Abs(dx)+math.Abs(dy))
}

// boxFarFromLine reports that every point of box r is certainly more
// than |dx|+|dy| from the line through grid points ab in the units of
// farFromLine, so that r holds no pixel centre that farFromLine(a, b, c,
// 1) keeps and no segment that meets ab. false means "maybe not".
func boxFarFromLine(a, b Point, r Rect) bool {
	dx, dy := b.X-a.X, b.Y-a.Y
	ex, ey := (r.Min.X/2+r.Max.X/2)-a.X, (r.Min.Y/2+r.Max.Y/2)-a.Y
	p, q := float64(dx*ey), float64(dy*ex)
	hx, hy := (r.Max.X-r.Min.X)/2, (r.Max.Y-r.Min.Y)/2
	// The added 3 covers the 1 above and the rounding of the centre and
	// the half sizes, which is below 1 for grid coordinates.
	return math.Abs(p-q)-8*epsilon*(math.Abs(p)+math.Abs(q)) >
		float64(math.Abs(dx)*(hy+3))+float64(math.Abs(dy)*(hx+3))
}

// searchAlong calls f for the entries of t whose box overlaps r, and
// skips parts of the tree that are far from the line through ab. A
// diagonal segment is near few of the entries in its bounding box. It
// spends nodeCost per tree node; f spends what it does with an entry.
func searchAlong[T any](t *RTree[T], r Rect, a, b Point, w *budget, f func(T) error) error {
	if t.root == nil {
		return nil
	}
	stack := []*rnode[T]{t.root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if err := w.spend(nodeCost); err != nil {
			return err
		}
		for i := range n.entries {
			e := &n.entries[i]
			switch {
			case !e.box.Overlaps(r):
			case n.leaf:
				if err := f(e.value); err != nil {
					return err
				}
			case !boxFarFromLine(a, b, e.box):
				stack = append(stack, e.child)
			}
		}
	}
	return nil
}

// hitsPixel reports whether the closed segment ab meets the half-open
// pixel [X−½, X+½) × [Y−½, Y+½) of grid point c. Pixels tile the plane,
// so every point lies in exactly one; the exact test keeps snap rounding
// consistent with the rounding of intersection points. a and b must be
// grid points (integers), so ab never runs along a pixel edge.
func hitsPixel(a, b, c Point) bool {
	x0, x1, y0, y1 := c.X-0.5, c.X+0.5, c.Y-0.5, c.Y+0.5
	minX, maxX := min(a.X, b.X), max(a.X, b.X)
	minY, maxY := min(a.Y, b.Y), max(a.Y, b.Y)
	if maxX < x0 || minX >= x1 || maxY < y0 || minY >= y1 || farFromLine(a, b, c, 0.5) {
		return false
	}
	// The open interior: the box test plus corners on both sides of the
	// line (separating axis test for convex sets).
	if maxX > x0 && minX < x1 && maxY > y0 && minY < y1 {
		pos, neg := false, false
		for _, q := range [4]Point{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}} {
			switch orientG(a, b, q) {
			case CounterClockwise:
				pos = true
			case Clockwise:
				neg = true
			}
		}
		if pos && neg {
			return true
		}
	}
	// The left edge without its top end, and the bottom edge without its
	// right end. ab is not collinear with either edge, so when it holds
	// the excluded end, that end is the only common point.
	if meetG(a, b, Point{x0, y0}, Point{x0, y1}) && !onSegG(a, b, Point{x0, y1}) {
		return true
	}
	return meetG(a, b, Point{x0, y0}, Point{x1, y0}) && !onSegG(a, b, Point{x1, y0})
}

// crossPixel returns the grid point whose pixel holds the crossing point
// of segments ab and cd, which must cross at a single point inside both.
// A float64 estimate with an error bound decides almost always; the rest
// is computed exactly with math/big.
func crossPixel(a, b, c, d Point) Point {
	if p, ok := crossPixelFilter(a, b, c, d); ok {
		return p
	}
	return crossPixelExact(a, b, c, d)
}

// crossPixelFilter is crossPixel's float64 estimate; false means too
// close to a pixel boundary to call.
func crossPixelFilter(a, b, c, d Point) (Point, bool) {
	dx, dy := b.X-a.X, b.Y-a.Y
	ex, ey := d.X-c.X, d.Y-c.Y
	fx, fy := c.X-a.X, c.Y-a.Y
	// t = num/den on ab.
	p1, p2 := float64(dx*ey), float64(dy*ex)
	q1, q2 := float64(fx*ey), float64(fy*ex)
	den, num := p1-p2, q1-q2
	errD := 3 * epsilon * (math.Abs(p1) + math.Abs(p2))
	errN := 3 * epsilon * (math.Abs(q1) + math.Abs(q2))
	if math.Abs(den) > 4*errD && math.Abs(num) > 4*errN {
		rel := 2*errN/math.Abs(num) + 2*errD/math.Abs(den) + 8*epsilon
		x, okx := roundEstimate(float64(num*dx)/den, rel)
		y, oky := roundEstimate(float64(num*dy)/den, rel)
		if okx && oky {
			return Point{a.X + x, a.Y + y}, true
		}
	}
	return Point{}, false
}

// roundEstimate returns floor(v + ½) for an estimate v with relative
// error at most rel, and false when that is too close to call.
func roundEstimate(v, rel float64) (float64, bool) {
	f := v + 0.5
	bound := math.Abs(v)*rel + 2*epsilon*math.Abs(f) + 0x1p-60
	k := math.Floor(f)
	if f-k <= bound || k+1-f <= bound {
		return 0, false
	}
	return k, true
}

func crossPixelExact(a, b, c, d Point) Point {
	bi := func(x float64) *big.Int { return big.NewInt(int64(x)) }
	dx, dy := bi(b.X-a.X), bi(b.Y-a.Y)
	ex, ey := bi(d.X-c.X), bi(d.Y-c.Y)
	fx, fy := bi(c.X-a.X), bi(c.Y-a.Y)
	den := new(big.Int).Mul(dx, ey)
	den.Sub(den, new(big.Int).Mul(dy, ex))
	num := new(big.Int).Mul(fx, ey)
	num.Sub(num, new(big.Int).Mul(fy, ex))
	if den.Sign() < 0 {
		den.Neg(den)
		num.Neg(num)
	}
	den2 := new(big.Int).Lsh(den, 1)
	round := func(o float64, dv *big.Int) float64 {
		// o + floor((2·num·dv + den) / (2·den))
		n := new(big.Int).Mul(num, dv)
		n.Lsh(n, 1)
		n.Add(n, den)
		n.Div(n, den2) // Euclidean division: floor for a positive divisor
		return o + float64(n.Int64())
	}
	return Point{round(a.X, dx), round(a.Y, dy)}
}
