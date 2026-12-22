package geom

import (
	"cmp"
	"math"
	"slices"
)

// IntersectCubic returns the points where c and d cross or touch, sorted
// by T: at most 9 unless the curves overlap. T is the parameter on c, U the parameter on d
// (the point is d.Eval(U)), and P is the point at T on c. For each hit,
// P and d.Eval(U) are within tol of each other. A touch is reported
// where the curves come within tol/2 of each other, and may be where
// they come within tol, and an end point of one curve within tol of the
// other always is, unless it counts as one with another hit. Two hits do
// when a point on each curve can move from one hit to the other, neither
// ever turning back, with the two at most 2·tol apart (to about 1
// percent); the hit where the curves are closest is kept. So a point
// where one curve crosses itself on the other gives a hit for each of its
// parameters.
// With a small tol, nearly equal curves around a near-cusp or a narrow
// loop can need too much work to decide this; then both hits are returned.
//
// overlap is true when the curves share a piece of positive length
// (for example d is part of c, or c reversed, or both are straight and
// lie on one line). hits then holds only the end points of the shared
// pieces. For straight curves on one line (both within tol/2 of it)
// these are the two ends of each part of the line covered by a run of
// each curve; a straight cubic can turn back and run over a part twice,
// so these can be more than 9.
//
// The method is fat-line Bézier clipping (Sederberg and Nishita),
// falling back to subdivision where a step clips less than 20 percent,
// and stopping when both pieces are straight within tol. Work is bounded
// independent of tol: a tol below 1e-12 of the curves' size, or below
// 2^-48 of their largest |coordinate| (16 units in the last place), or
// not finite, is raised to that. For two curves that nearly coincide
// over a long stretch without sharing it exactly, the search looks for
// the places where one changes sides of the other, in 256 steps along
// each curve; it can miss two crossings that lie closer together than a
// step, or one next to a cusp. When more than 9 hits remain, the closest
// neighbours are merged until 9 do. A non-finite control point gives no
// hits.
//
// Experimental: new in 0.3.
func (c CubicBez) IntersectCubic(d CubicBez, tol float64) (hits []CurveHit, overlap bool) {
	pts := [8]Point{c.P0, c.P1, c.P2, c.P3, d.P0, d.P1, d.P2, d.P3}
	m := 0.0
	for _, p := range pts {
		if !p.IsFinite() {
			return nil, false
		}
		m = max(m, math.Abs(p.X), math.Abs(p.Y))
	}
	// Scale by a power of two (exact, the parameters do not change) so
	// that differences neither overflow nor underflow.
	k := 0
	if m > 0 {
		_, k = math.Frexp(m)
	}
	sc := func(b CubicBez) CubicBez {
		f := func(p Point) Point { return Point{math.Ldexp(p.X, -k), math.Ldexp(p.Y, -k)} }
		return CubicBez{f(b.P0), f(b.P1), f(b.P2), f(b.P3)}
	}
	cs, ds := sc(c), sc(d)
	// P is computed on the scaled curve and scaled back, which is exact
	// and cannot overflow where c.Eval might.
	at := func(t float64) Point {
		p := cs.Eval(t)
		return Point{math.Ldexp(p.X, k), math.Ldexp(p.Y, k)}
	}
	box := BoundsOf(cs.P0, cs.P1, cs.P2, cs.P3).Union(BoundsOf(ds.P0, ds.P1, ds.P2, ds.P3))
	size := max(box.Dx(), box.Dy())
	stol := math.Ldexp(tol, -k)
	// Below the floor, rounding of the coordinates themselves (m is
	// about 1 after scaling) would decide.
	if floor := max(1e-12*size, 0x1p-48); !(stol >= floor) || !finite(stol) {
		stol = floor
	}
	if size == 0 {
		// Both curves are one point.
		if c.P0 == d.P0 {
			return []CurveHit{{T: 0, U: 0, P: c.P0}}, false
		}
		return nil, false
	}
	x := &cubicX{c: cs, d: ds, tol: stol}
	if ov := x.overlaps(); ov != nil {
		for i := range ov {
			ov[i].P = at(ov[i].T)
		}
		return ov, true
	}
	x.ends()
	if !x.clip(bpiece{cs, 0, 1}, bpiece{ds, 0, 1}, cubicWork, cubicMaxRaw) {
		// The curves nearly coincide somewhere. Search piece by piece,
		// so that such a stretch uses up only its own pieces' steps, and
		// look for crossings inside the stretch by the side of the curve.
		x.pieces()
		x.signChanges()
	}
	hits = x.merge()
	for i := range hits {
		hits[i].P = at(hits[i].T)
	}
	return hits, false
}

// cubicX is one run of IntersectCubic on scaled curves.
type cubicX struct {
	c, d CubicBez
	tol  float64
	hits []cubicHit
}

type cubicHit struct {
	t, u, gap float64
	end       bool // t or u is 0 or 1
}

// better reports whether h rather than o should stand for both.
func (h cubicHit) better(o cubicHit) bool {
	return h.gap < o.gap || h.gap == o.gap && h.end && !o.end
}

// bpiece is the part of a curve between parameters t0 and t1.
type bpiece struct {
	b      CubicBez
	t0, t1 float64
}

func (p bpiece) box(pad float64) Rect {
	return BoundsOf(p.b.P0, p.b.P1, p.b.P2, p.b.P3).Inset(-pad)
}

// flat returns the largest distance of the inner control points from
// the chord (from P0 when the chord has no length).
func (p bpiece) flat() float64 {
	ch := Segment{p.b.P0, p.b.P3}
	return max(ch.Dist(p.b.P1), ch.Dist(p.b.P2))
}

// size is the larger side of the control points' box.
func (p bpiece) size() float64 {
	r := p.box(0)
	return max(r.Dx(), r.Dy())
}

// sub returns the piece for the local parameters [a, b].
func (p bpiece) sub(a, b float64) bpiece {
	w := p.t1 - p.t0
	return bpiece{p.b.Sub(a, b), p.t0 + a*w, p.t0 + b*w}
}

// ends adds a hit for each end point of c and d that lies within tol of
// the other curve, so that curves joined at an end always meet there.
func (x *cubicX) ends() {
	add := func(t, u float64) {
		gap := x.c.Eval(t).Dist(x.d.Eval(u))
		if gap > x.tol {
			return
		}
		if gap <= 0x1p-50 {
			gap = 0 // only rounding; merge then prefers the end
		}
		x.hits = append(x.hits, cubicHit{t, u, gap, true})
	}
	for _, e := range [2]float64{0, 1} {
		u, _ := nearestT(x.d, x.c.Eval(e), x.tol)
		add(e, u)
		t, _ := nearestT(x.c, x.d.Eval(e), x.tol)
		add(t, e)
	}
}

// signChanges finds crossings of curves that nearly coincide, where the
// clipping search runs out of steps: it walks along each curve and looks
// for places where the side of the other curve it is on changes, then
// narrows them down by bisection. Two crossings between neighbouring
// samples cancel out and are missed.
func (x *cubicX) signChanges() {
	x.sideScan(x.c, x.d, func(t, u, gap float64) {
		x.hits = append(x.hits, cubicHit{t: t, u: u, gap: gap})
	})
	x.sideScan(x.d, x.c, func(u, t, gap float64) {
		x.hits = append(x.hits, cubicHit{t: t, u: u, gap: gap})
	})
}

func (x *cubicX) sideScan(p, q CubicBez, add func(tp, tq, gap float64)) {
	const n = 256
	dq := q.Deriv()
	// side returns the parameter w of q's nearest point in [lo, hi], and
	// a value whose sign tells the side of q that p's point at t is on.
	side := func(t, lo, hi float64) (w, s float64) {
		pt := p.Eval(t)
		w, _ = closestT(q.Sub(lo, hi), pt)
		w = lo + w*(hi-lo)
		return w, dq.Eval(w).Cross(pt.Sub(q.Eval(w)))
	}
	// nearest is side over the whole of q, in quarters so that it finds
	// the right branch near a point where q crosses itself.
	nearest := func(t float64) (w, s float64) {
		pt, best := p.Eval(t), math.Inf(1)
		for i := range 4 {
			wi, si := side(t, float64(i)/4, float64(i+1)/4)
			if d := q.Eval(wi).Dist(pt); d < best {
				w, s, best = wi, si, d
			}
		}
		return w, s
	}
	for k := range n {
		t0, t1 := float64(k)/n, float64(k+1)/n
		w0, s0 := nearest(t0)
		// Follow the same branch of q to t1.
		w1, s1 := side(t1, max(w0-1.0/16, 0), min(w0+1.0/16, 1))
		if s0*s1 < 0 {
			lo, hi := max(min(w0, w1)-1.0/n, 0), min(max(w0, w1)+1.0/n, 1)
			a, b := t0, t1
			for range 50 {
				m := a + (b-a)/2
				if _, s := side(m, lo, hi); s*s0 > 0 {
					a = m
				} else {
					b = m
				}
			}
			w, _ := side(b, lo, hi)
			if gap := p.Eval(b).Dist(q.Eval(w)); gap <= x.tol {
				add(b, w, gap)
			}
		}
	}
}

// Bounds on one call: cubicWork piece pairs for the search over the whole
// curves, and when that does not finish, pieceWork for each pair of 1/16
// of each curve. cubicMaxRaw and pieceMaxRaw bound the hits each search
// keeps. Curves that cross make a few raw hits per crossing; more mean
// the curves nearly coincide over a stretch.
const (
	cubicWork   = 1 << 12
	cubicMaxRaw = 64
	pieceWork   = 1 << 9
	pieceMaxRaw = 16
)

// pieces runs the clipping search on every pair of 1/16 of c and d.
func (x *cubicX) pieces() {
	const n = 16
	var ds [n]bpiece
	for j := range ds {
		ds[j] = bpiece{x.d, 0, 1}.sub(float64(j)/n, float64(j+1)/n)
	}
	for i := range n {
		a := bpiece{x.c, 0, 1}.sub(float64(i)/n, float64(i+1)/n)
		for _, b := range ds {
			x.clip(a, b, pieceWork, pieceMaxRaw)
		}
	}
}

// clip runs the clipping search on two pieces and reports whether it
// finished before it looked at work pairs or found maxRaw hits.
func (x *cubicX) clip(pa, pb bpiece, work, maxRaw int) bool {
	type pair struct{ a, b bpiece }
	stack := []pair{{pa, pb}}
	tol := x.tol
	maxRaw += len(x.hits)
	for steps := 0; len(stack) > 0; steps++ {
		if steps >= work || len(x.hits) >= maxRaw {
			return false
		}
		pr := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		a, b := pr.a, pr.b
		if !a.box(tol / 2).Overlaps(b.box(tol / 2)) {
			continue
		}
		if a.flat() <= tol/4 && b.flat() <= tol/4 {
			if x.flatHit(a, b) || a.size() <= 64*tol && b.size() <= 64*tol {
				continue
			}
			// The pieces meet but the refined parameters are not yet
			// within tol: go on with smaller pieces.
			if a.size() >= b.size() {
				stack = append(stack, pair{a.sub(0, 0.5), b}, pair{a.sub(0.5, 1), b})
			} else {
				stack = append(stack, pair{a, b.sub(0, 0.5)}, pair{a, b.sub(0.5, 1)})
			}
			continue
		}
		la, ha, ok := fatClip(a.b, b.b, tol)
		if !ok {
			continue
		}
		a2 := a.sub(la, ha)
		lb, hb, ok := fatClip(b.b, a2.b, tol)
		if !ok {
			continue
		}
		b2 := b.sub(lb, hb)
		if ha-la > 0.8 || hb-lb > 0.8 {
			// Too little clipped: split the larger piece.
			sa := a2.box(0)
			sb := b2.box(0)
			if max(sa.Dx(), sa.Dy()) >= max(sb.Dx(), sb.Dy()) {
				stack = append(stack, pair{a2.sub(0, 0.5), b2}, pair{a2.sub(0.5, 1), b2})
			} else {
				stack = append(stack, pair{a2, b2.sub(0, 0.5)}, pair{a2, b2.sub(0.5, 1)})
			}
			continue
		}
		stack = append(stack, pair{a2, b2})
	}
	return true
}

// fatClip returns the local parameter range [lo, hi] of a outside which
// a lies further than tol from the fat line of b (the strip around b's
// chord that holds b's control points), or ok false when all of a does.
// The distances of a form a Bézier function over the points (i/3, e_i),
// which lies in their convex hull; the range is where the hull meets the
// strip, found from the segments between all pairs of the four points.
func fatClip(a, b CubicBez, tol float64) (lo, hi float64, ok bool) {
	dir := b.P3.Sub(b.P0)
	if l := dir.Len(); l <= tol/16 {
		// Short chord: use the control point furthest from P0.
		dir = b.P1.Sub(b.P0)
		if v := b.P2.Sub(b.P0); v.Len() > dir.Len() {
			dir = v
		}
		if dir.Len() <= tol/16 {
			return 0, 1, true // b is within tol of a point; no clipping
		}
	}
	n := Point{-dir.Y, dir.X}.Mul(1 / dir.Len())
	dist := func(p Point) float64 { return n.Dot(p.Sub(b.P0)) }
	dmin, dmax := 0.0, 0.0
	for _, p := range [3]Point{b.P1, b.P2, b.P3} {
		v := dist(p)
		dmin, dmax = min(dmin, v), max(dmax, v)
	}
	dmin, dmax = dmin-tol, dmax+tol
	e := [4]float64{dist(a.P0), dist(a.P1), dist(a.P2), dist(a.P3)}
	lo, hi = 2, -1
	take := func(t float64) {
		lo, hi = min(lo, t), max(hi, t)
	}
	for i, v := range e {
		if v >= dmin && v <= dmax {
			take(float64(i) / 3)
		}
	}
	for i := range 4 {
		for j := i + 1; j < 4; j++ {
			ei, ej := e[i], e[j]
			ti, tj := float64(i)/3, float64(j)/3
			for _, lev := range [2]float64{dmin, dmax} {
				if (ei-lev)*(ej-lev) < 0 {
					take(ti + (tj-ti)*(lev-ei)/(ej-ei))
				}
			}
		}
	}
	if lo > hi {
		return 0, 0, false
	}
	return clamp01(lo), clamp01(hi), true
}

// flatHit records where two pieces that are straight within tol/4 come
// within tol of each other, refining the parameters on the curves. It
// returns false when the pieces come that close but the refined points
// are not within tol of each other.
func (x *cubicX) flatHit(a, b bpiece) bool {
	sa, sb := Segment{a.b.P0, a.b.P3}, Segment{b.b.P0, b.b.P3}
	var pa, pb Point
	if in := sa.Intersect(sb); in.Kind != NoIntersection {
		pa, pb = in.P, in.P
	} else {
		best := math.Inf(1)
		try := func(p, q Point) {
			if d := p.Dist(q); d < best {
				best, pa, pb = d, p, q
			}
		}
		q, _ := sb.Closest(sa.A)
		try(sa.A, q)
		q, _ = sb.Closest(sa.B)
		try(sa.B, q)
		q, _ = sa.Closest(sb.A)
		try(q, sb.A)
		q, _ = sa.Closest(sb.B)
		try(q, sb.B)
		if best > x.tol {
			return true
		}
	}
	mid := pa.Lerp(pb, 0.5)
	ta, _ := closestT(a.b, mid)
	ub, _ := closestT(b.b, mid)
	// Alternate between the curves to approach the closest pair of
	// points: at a tangency Newton's system is singular, and the
	// chords' meeting point can be up to tol/4 off either curve.
	for range 6 {
		ub, _ = closestT(b.b, a.b.Eval(ta))
		ta, _ = closestT(a.b, b.b.Eval(ub))
	}
	t := a.t0 + ta*(a.t1-a.t0)
	u := b.t0 + ub*(b.t1-b.t0)
	t, u, gap := x.newton(t, u, a, b)
	if gap > x.tol {
		return false
	}
	h := cubicHit{t: t, u: u, gap: gap}
	// Where the curves nearly coincide, the search finds one hit per
	// small piece, one after the other; join each to the one before.
	if n := len(x.hits); n > 0 {
		last := x.hits[n-1]
		a, b := last, h
		if b.t < a.t {
			a, b = b, a
		}
		if x.even(a, b, 8) {
			if h.better(last) {
				x.hits[n-1] = h
			}
			return true
		}
	}
	x.hits = append(x.hits, h)
	return true
}

// newton improves t and u (within the pieces' ranges) with up to four
// Newton steps on c(t) − d(u) = 0, keeping a step only when it brings
// the points closer. At a tangency the system is singular and t, u stay
// as they are. It returns the gap |c(t) − d(u)|.
func (x *cubicX) newton(t, u float64, a, b bpiece) (float64, float64, float64) {
	dc, dd := x.c.Deriv(), x.d.Deriv()
	gap := x.c.Eval(t).Dist(x.d.Eval(u))
	for range 4 {
		if gap == 0 {
			break
		}
		f := x.c.Eval(t).Sub(x.d.Eval(u))
		ct, du := dc.Eval(t), dd.Eval(u)
		det := -ct.Cross(du)
		if !(math.Abs(det) > 1e-12*ct.Len()*du.Len()) {
			break
		}
		nt := min(max(t+f.Cross(du)/det, a.t0), a.t1)
		nu := min(max(u-ct.Cross(f)/det, b.t0), b.t1)
		ng := x.c.Eval(nt).Dist(x.d.Eval(nu))
		if !(ng < gap) {
			break
		}
		t, u, gap = nt, nu, ng
	}
	return t, u, gap
}

// merge sorts the hits by t, then u, and joins neighbours that joined
// accepts, keeping the one with the smallest gap. Where one curve passes
// a point more than once, hits with nearly the same t and different u
// come mixed, so each hit is compared with a few kept before it. At most
// 9 remain.
func (x *cubicX) merge() []CurveHit {
	hs := x.hits
	slices.SortFunc(hs, func(a, b cubicHit) int {
		switch {
		case a.t < b.t:
			return -1
		case a.t > b.t:
			return 1
		}
		return cmp.Compare(a.u, b.u)
	})
	var out []cubicHit
	for _, h := range hs {
		// h may join several kept hits that did not join each other.
		for k := len(out) - 1; k >= max(len(out)-4, 0); k-- {
			a, b := out[k], h
			if b.t < a.t {
				a, b = b, a
			}
			if !x.joined(a, b) {
				continue
			}
			if !h.better(out[k]) {
				h = out[k]
			}
			out = slices.Delete(out, k, k+1)
		}
		out = append(out, h)
	}
	slices.SortStableFunc(out, func(a, b cubicHit) int { return cmp.Compare(a.t, b.t) })
	// More than 9 means the curves nearly coincide somewhere: merge the
	// two neighbours closest in parameters until 9 remain, so that
	// dense runs collapse and isolated crossings stay.
	for len(out) > 9 {
		k, best := 0, math.Inf(1)
		for i := 0; i+1 < len(out); i++ {
			if d := out[i+1].t - out[i].t + math.Abs(out[i+1].u-out[i].u); d < best {
				k, best = i, d
			}
		}
		if out[k+1].better(out[k]) {
			out[k] = out[k+1]
		}
		out = slices.Delete(out, k+1, k+2)
	}
	res := make([]CurveHit, len(out))
	for i, h := range out {
		res[i] = CurveHit{T: h.t, U: h.u}
	}
	return res
}

// joined reports whether hits a and b are one: whether two walkers can go
// along c from a.t to b.t and along d from a.u to b.u, never stepping
// back, and stay within 2·tol of each other (the Fréchet distance of the
// two stretches is at most 2·tol). So hits on a stretch where the curves
// nearly coincide are one, but two hits where one curve crosses itself on
// the other are not: between them at least one curve goes around a loop
// alone, or both go around it in opposite directions.
//
// Tests on the curves come first: apart finds points of one stretch that
// are over 2·tol from the other; even and together find a walk on nearly
// equal curves. Then the walk is decided on polylines with a known error,
// made finer until the error does not matter. When that takes too many
// points the hits stay two.
func (x *cubicX) joined(a, b cubicHit) bool {
	if a.t == b.t && a.u == b.u {
		return true
	}
	if x.apart(x.c, x.d, a.t, b.t, a.u, b.u) || x.apart(x.d, x.c, a.u, b.u, a.t, b.t) {
		return false
	}
	if x.even(a, b, 64) || x.together(a, b) {
		return true
	}
	d := 2 * x.tol
	for eps := x.tol / 8; eps > x.tol/1000; eps /= 8 {
		ps, ok := polyline(x.c, a.t, b.t, eps)
		if !ok {
			return false
		}
		qs, ok := polyline(x.d, a.u, b.u, eps)
		if !ok || !walkWithin(ps, qs, d+2*eps) {
			return false
		}
		if walkWithin(ps, qs, d-2*eps) {
			return true
		}
	}
	return false
}

// together tries to find a walk from a to b within 2·tol. It splits c's
// stretch in halves and d's at the nearest points to c's, until walkers
// at even speeds on each pair of parts stay together, which the control
// points prove. true is certain; false means that this found no walk.
func (x *cubicX) together(a, b cubicHit) bool {
	d := 2 * x.tol
	type pair struct{ p, q CubicBez }
	first := pair{stretch(x.c, a.t, b.t), stretch(x.d, a.u, b.u)}
	if first.p.P0.Dist(first.q.P0) > d || first.p.P3.Dist(first.q.P3) > d {
		return false
	}
	stack := []pair{first}
	for steps := 0; len(stack) > 0; steps++ {
		if steps > 1024 || len(stack) > 24 {
			return false
		}
		pr := stack[len(stack)-1]
		p, q := pr.p, pr.q
		if max(p.P1.Dist(q.P1), p.P2.Dist(q.P2)) <= d {
			stack = stack[:len(stack)-1]
			continue
		}
		p1, p2 := p.Split(0.5)
		u, dist := closestT(q, p1.P3)
		if dist > d {
			return false
		}
		q1, q2 := q.Split(u)
		stack[len(stack)-1] = pair{p2, q2}
		stack = append(stack, pair{p1, q1})
	}
	return true
}

// stretch returns the part of b from t0 to t1, reversed when t1 < t0.
func stretch(b CubicBez, t0, t1 float64) CubicBez {
	if t0 > t1 {
		s := b.Sub(t1, t0)
		return CubicBez{s.P3, s.P2, s.P1, s.P0}
	}
	return b.Sub(t0, t1)
}

// polyline returns points of b from t0 to t1 so that walkers along b and
// along the polyline through them can stay within eps of each other. ok
// is false when that takes more than 1024 segments.
func polyline(b CubicBez, t0, t1, eps float64) (pts []Point, ok bool) {
	s := stretch(b, t0, t1)
	pts = append(pts, s.P0)
	stack := []CubicBez{s}
	for len(stack) > 0 {
		p := stack[len(stack)-1]
		if chordWalk(p) <= eps {
			stack = stack[:len(stack)-1]
			pts = append(pts, p.P3)
			continue
		}
		if len(pts)+len(stack) > 1024 {
			return nil, false
		}
		l, r := p.Split(0.5)
		stack[len(stack)-1] = r
		stack = append(stack, l)
	}
	return pts, true
}

// chordWalk returns a bound on how far apart walkers along b and along
// its chord have to be.
func chordWalk(b CubicBez) float64 {
	// A chord walked at an even speed is a cubic with control points on
	// its thirds, and two cubics differ by no more than their control
	// points do.
	dev := max(b.P1.Dist(b.P0.Lerp(b.P3, 1.0/3)), b.P2.Dist(b.P0.Lerp(b.P3, 2.0/3)))
	// When b moves one way along the chord, walkers can stay side by
	// side, and only the distance across counts.
	v := b.P3.Sub(b.P0)
	l := v.Len()
	if l == 0 {
		return dev
	}
	a1, a2, a3 := v.Dot(b.P1.Sub(b.P0))/l, v.Dot(b.P2.Sub(b.P0))/l, l
	if a1 >= 0 && a2 >= a1 && a3 >= a2 {
		dev = min(dev, max(math.Abs(v.Cross(b.P1.Sub(b.P0))), math.Abs(v.Cross(b.P2.Sub(b.P0))))/l)
	}
	return dev
}

// even reports whether walkers at even speeds stay within 2·tol of each
// other from a to b, at n+1 points.
func (x *cubicX) even(a, b cubicHit, n int) bool {
	for k := range n + 1 {
		f := float64(k) / float64(n)
		if x.c.Eval(a.t+f*(b.t-a.t)).Dist(x.d.Eval(a.u+f*(b.u-a.u))) > 2*x.tol {
			return false
		}
	}
	return true
}

// apart reports whether one of 27 points of p between p0 and p1 is more
// than 2·tol from the stretch of q between q0 and q1. The points are
// closer together toward the ends, where a small loop is easy to miss.
func (x *cubicX) apart(p, q CubicBez, p0, p1, q0, q1 float64) bool {
	if p0 == p1 {
		return false
	}
	piece := q.Sub(min(q0, q1), max(q0, q1))
	far := func(f float64) bool {
		pt := p.Eval(p0 + f*(p1-p0))
		return pt.Dist(q.Eval(q0+f*(q1-q0))) > 2*x.tol && !within(piece, pt, 2*x.tol)
	}
	for k := 1; k < 16; k++ {
		if far(float64(k) / 16) {
			return true
		}
	}
	for f := 1.0 / 32; f > 1.0/2048; f /= 2 {
		if far(f) || far(1-f) {
			return true
		}
	}
	return false
}

// within reports whether p is within d of b. It looks for the nearest
// point in b as a whole and then in eighths of b, because near a point
// where b crosses itself one search can end on the wrong branch.
func within(b CubicBez, p Point, d float64) bool {
	if _, dist := closestT(b, p); dist <= d {
		return true
	}
	for i := range 8 {
		if _, dist := closestT(b.Sub(float64(i)/8, float64(i+1)/8), p); dist <= d {
			return true
		}
	}
	return false
}

// walkWithin reports whether the Fréchet distance of the polylines ps
// and qs (of at least two points) is at most d: whether two walkers can
// go along them from start to end, never stepping back, and stay within
// d of each other. It is Alt and Godau's free-space test: for each pair
// of segments it finds which points of the cell's right and top edges
// the walkers can reach.
func walkWithin(ps, qs []Point, d float64) bool {
	type span struct{ lo, hi float64 } // empty when lo > hi
	none := span{1, 0}
	// free returns the part of segment ab within d of p.
	free := func(a, b, p Point) span {
		v, w := b.Sub(a), a.Sub(p)
		aa, bb, inA := v.Dot(v), v.Dot(w), w.Len() <= d
		if aa == 0 {
			if inA {
				return span{0, 1}
			}
			return none
		}
		// The line passes p at |v×w|/|v|. Comparing that with d keeps d²
		// from being lost in the much larger squares of a long segment.
		l := math.Sqrt(aa)
		h := math.Abs(v.Cross(w)) / l
		if h > d {
			return none
		}
		r := l * math.Sqrt((d-h)*(d+h))
		s := span{max((-bb-r)/aa, 0), min((-bb+r)/aa, 1)}
		// The ends of the segment decide the way into the next cell:
		// take them from the distances, not from the rounded roots.
		if inA {
			s.lo = 0
		}
		if b.Dist(p) <= d {
			s.hi = 1
		}
		return s
	}
	n, m := len(ps)-1, len(qs)-1
	if ps[0].Dist(qs[0]) > d || ps[n].Dist(qs[m]) > d {
		return false
	}
	// left[j] is the reachable part of qs[j]qs[j+1] for the walker at
	// ps[i]; bottom that of ps[i]ps[i+1] for the other one at qs[j].
	left := make([]span, m)
	open := true
	for j := range left {
		left[j] = none
		if f := free(qs[j], qs[j+1], ps[0]); open && f.lo == 0 && f.lo <= f.hi {
			left[j] = f
		}
		open = left[j].lo == 0 && left[j].hi == 1
	}
	open = true
	var bottom span
	for i := range n {
		bottom = none
		if f := free(ps[i], ps[i+1], qs[0]); open && f.lo == 0 && f.lo <= f.hi {
			bottom = f
		}
		open = bottom.lo == 0 && bottom.hi == 1
		reached := bottom.lo <= bottom.hi
		for j := range m {
			right, top := none, none
			inLeft, inBottom := left[j].lo <= left[j].hi, bottom.lo <= bottom.hi
			if inLeft || inBottom {
				reached = true
				right = free(qs[j], qs[j+1], ps[i+1])
				top = free(ps[i], ps[i+1], qs[j+1])
				if !inBottom {
					right.lo = max(right.lo, left[j].lo)
				}
				if !inLeft {
					top.lo = max(top.lo, bottom.lo)
				}
			}
			left[j], bottom = right, top
		}
		if !reached {
			return false
		}
	}
	return left[m-1].lo <= left[m-1].hi && left[m-1].hi == 1 ||
		bottom.lo <= bottom.hi && bottom.hi == 1
}

// overlaps finds the pieces the curves share. Straight curves on one
// line are handled as intervals on it (straightOverlap). Otherwise a
// shared piece is part of one curve traced by the other, so it ends at
// an end point of c or d. It takes every end point that lies within tol
// of the other curve and checks, for each pair of them in order along
// c, that 33 points of c between them lie within tol/2 of d (for a
// cubic offset from d, that bounds the offset between the points by
// about tol), that the matching parameters on d run one way (or simply
// that sameSpeed holds), and that one point is more than tol from both ends (so the piece has length; a
// closed curve's two ends are one point). It returns nil when the curves
// share nothing of positive length.
func (x *cubicX) overlaps() []CurveHit {
	if ov, ok := x.straightOverlap(); ok {
		return ov
	}
	tol := x.tol
	var cand []cubicHit
	add := func(t, u float64) {
		for _, h := range cand {
			if h.t == t {
				return
			}
		}
		cand = append(cand, cubicHit{t: t, u: u})
	}
	for _, t := range [2]float64{0, 1} {
		if u, dist := nearestT(x.d, x.c.Eval(t), tol); dist <= tol {
			add(t, u)
		}
	}
	for _, u := range [2]float64{0, 1} {
		if t, dist := nearestT(x.c, x.d.Eval(u), tol); dist <= tol {
			add(t, u)
		}
	}
	if len(cand) < 2 {
		return nil
	}
	slices.SortFunc(cand, func(a, b cubicHit) int {
		switch {
		case a.t < b.t:
			return -1
		case a.t > b.t:
			return 1
		}
		return 0
	})
	var out []CurveHit
	for i := 0; i+1 < len(cand); i++ {
		a, b := cand[i], cand[i+1]
		pa, pb := x.c.Eval(a.t), x.c.Eval(b.t)
		if ua, ub, ok := x.sameSpeed(a, b); ok {
			out = appendPiece(out, CurveHit{T: a.t, U: ua}, CurveHit{T: b.t, U: ub})
			continue
		}
		shared, long := true, false
		prev, dir := math.NaN(), 0.0
		const n = 33
		for k := 1; k <= n && shared; k++ {
			p := x.c.Eval(a.t + (b.t-a.t)*float64(k)/(n+1))
			u, dist := nearestT(x.d, p, tol)
			if dist > tol/2 {
				shared = false
			}
			if p.Dist(pa) > tol && p.Dist(pb) > tol {
				long = true
			}
			// The parameters on d must run one way. (The ends are left
			// out: on a closed d an end matches both u = 0 and u = 1.)
			if step := u - prev; math.Abs(step) > 1e-9 {
				if dir != 0 && step*dir < 0 {
					shared = false
				}
				dir = step
			}
			prev = u
		}
		if !shared || !long {
			continue
		}
		out = appendPiece(out, CurveHit{T: a.t, U: a.u}, CurveHit{T: b.t, U: b.u})
	}
	return out
}

// appendPiece adds the shared piece from a to b to out. Pieces that
// follow on from each other are one shared piece.
func appendPiece(out []CurveHit, a, b CurveHit) []CurveHit {
	if n := len(out); n > 0 && out[n-1].T == a.T {
		out[n-1] = b
		return out
	}
	return append(out, a, b)
}

// sameSpeed reports whether the piece of c between a and b runs along d
// at an even rate: the points at equal fractions of both parameter
// ranges are within tol/2 of each other, and one is more than tol from
// both ends. Two cubics that trace the same curve always do, also where
// it has a cusp or a sharp turn, near which the nearest point of d can
// be on the wrong side of the turn. It returns the parameters on d; a
// closed d's end may be taken as 0 or 1.
func (x *cubicX) sameSpeed(a, b cubicHit) (ua, ub float64, ok bool) {
	closed := x.d.P0.Dist(x.d.P3) <= x.tol
	alts := func(u float64) []float64 {
		if closed && (u == 0 || u == 1) {
			return []float64{u, 1 - u}
		}
		return []float64{u}
	}
	pa, pb := x.c.Eval(a.t), x.c.Eval(b.t)
	for _, ua := range alts(a.u) {
		for _, ub := range alts(b.u) {
			const n = 33
			same, long := ua != ub, false
			for k := 1; k <= n && same; k++ {
				f := float64(k) / (n + 1)
				p := x.c.Eval(a.t + (b.t-a.t)*f)
				same = p.Dist(x.d.Eval(ua+(ub-ua)*f)) <= x.tol/2
				long = long || p.Dist(pa) > x.tol && p.Dist(pb) > x.tol
			}
			if same && long {
				return ua, ub, true
			}
		}
	}
	return 0, 0, false
}

// straightOverlap handles curves that both lie within tol/2 of one
// line (ok false otherwise): along the control points' principal axis,
// in the middle of the band the two curves' normal offsets span. Each curve is split at the points where it
// turns back along the line (a straight cubic can double back) into
// legs that run one way; each pair of legs, one from each curve, shares
// the part of the line both cover, when that is longer than tol. The
// result is the two ends of every such part, with the parameters on the
// two legs where they reach it, sorted by T.
func (x *cubicX) straightOverlap() ([]CurveHit, bool) {
	// The line: through the control points' centroid along their
	// principal axis.
	pts := [8]Point{x.c.P0, x.c.P1, x.c.P2, x.c.P3, x.d.P0, x.d.P1, x.d.P2, x.d.P3}
	var a Point
	for _, p := range pts {
		a = a.Add(p.Mul(1.0 / 8))
	}
	var sxx, sxy, syy float64
	for _, p := range pts {
		v := p.Sub(a)
		sxx, sxy, syy = sxx+v.X*v.X, sxy+v.X*v.Y, syy+v.Y*v.Y
	}
	if sxx+syy <= x.tol*x.tol {
		return nil, false
	}
	th := math.Atan2(2*sxy, sxx-syy) / 2
	dir := Point{math.Cos(th), math.Sin(th)}
	n := Point{-dir.Y, dir.X}
	// The normal offset of a curve is a cubic in t; its range over
	// [0, 1] comes from the ends and the roots of its derivative. Both
	// curves within a band of width tol means both within tol/2 of the
	// band's middle line.
	omin, omax := math.Inf(1), math.Inf(-1)
	for _, cb := range [2]CubicBez{x.c, x.d} {
		for _, t := range append([]float64{0, 1}, turnBacks(cb, n, true)...) {
			o := n.Dot(cb.Eval(t).Sub(a))
			omin, omax = min(omin, o), max(omax, o)
		}
	}
	if omax-omin > x.tol {
		return nil, false
	}
	a = a.Add(n.Mul((omin + omax) / 2))
	proj := func(cb CubicBez, t float64) float64 { return dir.Dot(cb.Eval(t).Sub(a)) }
	type leg struct{ t0, t1, v0, v1 float64 }
	legs := func(cb CubicBez) []leg {
		bp := append(append([]float64{0}, turnBacks(cb, dir, false)...), 1)
		var ls []leg
		for i := 0; i+1 < len(bp); i++ {
			ls = append(ls, leg{bp[i], bp[i+1], proj(cb, bp[i]), proj(cb, bp[i+1])})
		}
		return ls
	}
	// at returns the parameter on the leg where the projection is v,
	// by bisection (the projection runs one way on a leg).
	at := func(cb CubicBez, l leg, v float64) float64 {
		switch v {
		case l.v0:
			return l.t0
		case l.v1:
			return l.t1
		}
		lo, hi := l.t0, l.t1
		up := l.v1 >= l.v0
		for range 64 {
			m := lo + (hi-lo)/2
			if (proj(cb, m) < v) == up {
				lo = m
			} else {
				hi = m
			}
		}
		return lo + (hi-lo)/2
	}
	var out []CurveHit
	for _, lc := range legs(x.c) {
		for _, ld := range legs(x.d) {
			lo := max(min(lc.v0, lc.v1), min(ld.v0, ld.v1))
			hi := min(max(lc.v0, lc.v1), max(ld.v0, ld.v1))
			if hi-lo <= x.tol {
				continue
			}
			for _, v := range [2]float64{lo, hi} {
				h := CurveHit{T: at(x.c, lc, v), U: at(x.d, ld, v)}
				if x.c.Eval(h.T).Dist(x.d.Eval(h.U)) > x.tol {
					return nil, false // leave it to the general search
				}
				// Two runs that meet at a turning point give it twice.
				if !slices.Contains(out, h) {
					out = append(out, h)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(p, q CurveHit) int {
		switch {
		case p.T < q.T:
			return -1
		case p.T > q.T:
			return 1
		}
		return 0
	})
	return out, true
}

// turnBacks returns the parameters in (0, 1) where b, projected on dir,
// turns back: where the projection's derivative changes sign. With all
// true it returns every root of the derivative instead (the projection's
// extremes and flat points).
func turnBacks(b CubicBez, dir Point, all bool) []float64 {
	dq := b.Deriv()
	q0, q1, q2 := dir.Dot(dq.P0), dir.Dot(dq.P1), dir.Dot(dq.P2)
	deriv := func(t float64) float64 {
		return q0*(1-t)*(1-t) + 2*q1*(1-t)*t + q2*t*t
	}
	var ts []float64
	for _, t := range rootsIn01([]float64{q0, 2 * (q1 - q0), q0 - 2*q1 + q2}, all) {
		if t <= 0 || t >= 1 {
			continue
		}
		if !all {
			const h = 1e-7
			if l, r := deriv(max(t-h, 0)), deriv(min(t+h, 1)); !(l*r < 0) {
				continue // touches zero without turning back
			}
		}
		ts = append(ts, t)
	}
	return ts
}

// closestT returns a parameter of b whose point is close to the point
// of b nearest p, and its distance, with bounded work: the best of 17
// samples, refined by golden-section search between its neighbours.
// It is meant for short, nearly straight pieces, where the distance has
// one minimum; elsewhere it may return a local minimum.
func closestT(b CubicBez, p Point) (t, dist float64) {
	const n = 16
	best, bd := 0.0, math.Inf(1)
	for i := 0; i <= n; i++ {
		u := float64(i) / n
		if d := b.Eval(u).Dist(p); d < bd {
			best, bd = u, d
		}
	}
	lo, hi := max(best-1.0/n, 0), min(best+1.0/n, 1)
	const g = 0.6180339887498949
	m1, m2 := hi-g*(hi-lo), lo+g*(hi-lo)
	d1, d2 := b.Eval(m1).Dist(p), b.Eval(m2).Dist(p)
	for range 80 {
		if d1 <= d2 {
			hi, m2, d2 = m2, m1, d1
			m1 = hi - g*(hi-lo)
			d1 = b.Eval(m1).Dist(p)
		} else {
			lo, m1, d1 = m1, m2, d2
			m2 = lo + g*(hi-lo)
			d2 = b.Eval(m2).Dist(p)
		}
	}
	for _, u := range [2]float64{m1, m2} {
		if d := b.Eval(u).Dist(p); d < bd {
			best, bd = u, d
		}
	}
	return best, bd
}

// nearestT is [CubicBez.Nearest] refined around its answer with
// closestT, since Nearest is accurate only to about 1e-12 of b's size,
// which can be as large as tol.
func nearestT(b CubicBez, p Point, tol float64) (t, dist float64) {
	t, dist = b.Nearest(p, tol/16)
	lo, hi := max(t-1.0/64, 0), min(t+1.0/64, 1)
	dist = b.Eval(t).Dist(p)
	u, _ := closestT(b.Sub(lo, hi), p)
	u = lo + u*(hi-lo)
	// Measure on b itself: near the smallest tol, rounding in Sub counts.
	if d := b.Eval(u).Dist(p); d < dist {
		t, dist = u, d
	}
	return t, dist
}
