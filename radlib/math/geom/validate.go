package geom

import (
	"fmt"
	"slices"
)

// Validate reports whether p is valid as described on [Polygon]: every
// ring a simple ring with at least three distinct vertices and non-zero
// area, Outer counter-clockwise and holes clockwise, every hole inside
// Outer, no hole inside another, rings meeting only at isolated points
// where they touch without crossing, and an interior that is connected
// (rings that touch each other in a cycle cut it in two). Consecutive
// repeated vertices, and a last vertex equal to the first, are allowed.
// The zero Polygon is valid (it is empty).
//
// The result is nil, or an [*InputError] wrapping [ErrInvalid] with
// Problem, Ring (0 for Outer, i+1 for Holes[i]), Vertex and At set to
// the first problem found; or one wrapping [ErrNonFinite] that names the
// first NaN or infinite coordinate; or an error wrapping [ErrTooLarge]
// when p has more vertices, touch points or work than lim allows (nil
// lim means the defaults).
//
// Validate is exact: it decides every question with [Orient] on the
// given float64 coordinates and never rounds. It uses a sweep line:
// O((n + k) log n) comparisons for n vertices and k touch points. When a
// hole or polygon lies in the wrong place, finding out which costs a
// point-in-ring test for each hole and for each pair of rings with one
// bounding box inside the other. All of it counts against lim.MaxWork.
// An orientation that float64 arithmetic cannot decide (nearly collinear
// points that are not on a common grid, or coordinates beyond about
// 1e±130) takes about a microsecond and counts as 64 steps.
//
// Experimental: new in 0.3.
func (p Polygon) Validate(lim *Limits) error {
	return validate("Validate", MultiPolygon{p}, lim)
}

// Validate reports whether mp is valid: every polygon valid as for
// [Polygon.Validate], and no two polygons overlapping. Polygons may touch
// each other at isolated points; they may not share an edge or cross.
// Ring numbers in the error count rings in [MultiPolygon.Rings] order.
// Empty polygons (the zero Polygon) are allowed and ignored.
//
// Experimental: new in 0.3.
func (mp MultiPolygon) Validate(lim *Limits) error {
	return validate("Validate", mp, lim)
}

// vring is one ring under validation, with consecutive duplicate
// vertices removed.
type vring struct {
	pts    []Point
	orig   []int // index in the caller's ring of each pts entry
	poly   int
	hole   bool
	num    int // ring number reported in errors
	bound  Rect
	orient Orientation
	idx    *ringIndex
}

// vedge is an edge of a vring, stored with a before b in lexLess order.
type vedge struct {
	a, b Point
	ring int32
	i    int32 // the edge runs from pts[i] to pts[i+1] (cyclically)
}

type vhalf struct {
	q    Point // the far end of the half-edge leaving the event point
	ring int32
	e    int32
}

type validator struct {
	op    string
	lim   Limits
	w     *budget
	rings []vring
	edges []vedge

	order []int32 // the rings in the order the sweep met them
	under []int32 // per ring: the edge just below its first vertex, or -1

	uf      []int32 // union-find over rings, for the touch graph
	disc    *InputError
	touches int

	hs     []vhalf
	counts map[int32]int
	stack  []int32
	mid    []int32
	at     []int32
}

func validate(op string, mp MultiPolygon, lim *Limits) error {
	_, err := validated(op, mp, lim)
	return err
}

// validated validates mp and, when it is valid, returns the validator:
// its rings, its edges sorted by left end, and what is left of the budget.
func validated(op string, mp MultiPolygon, lim *Limits) (*validator, error) {
	var l Limits
	if lim != nil {
		l = *lim
	}
	total := 0
	for _, p := range mp {
		total += len(p.Outer)
		for _, h := range p.Holes {
			total += len(h)
		}
	}
	if total > l.maxVertices() {
		return nil, fmt.Errorf("geom: %s: %d vertices, limit %d: %w", op, total, l.maxVertices(), ErrTooLarge)
	}
	num := 0
	for _, p := range mp {
		for k := -1; k < len(p.Holes); k++ {
			r := p.Outer
			if k >= 0 {
				r = p.Holes[k]
			}
			for i, q := range r {
				if !q.IsFinite() {
					return nil, &InputError{Op: op, Ring: num, Vertex: i, Err: ErrNonFinite}
				}
			}
			num++
		}
	}
	v := &validator{op: op, lim: l, w: newBudget(op, l), counts: map[int32]int{}}
	num = 0
	for pi, p := range mp {
		if len(p.Outer) == 0 && len(p.Holes) == 0 {
			num++
			continue
		}
		for k := -1; k < len(p.Holes); k++ {
			r := p.Outer
			if k >= 0 {
				r = p.Holes[k]
			}
			if err := v.addRing(r, pi, k >= 0, num); err != nil {
				if v.w.left < 0 {
					return nil, v.w.spend(0)
				}
				return nil, err
			}
			num++
		}
	}
	if len(v.rings) == 0 {
		return v, nil
	}
	err := v.run()
	if v.w.left < 0 {
		// A predicate or search may have run out of budget and stopped, so what
		// was found since then means nothing.
		return nil, v.w.spend(0)
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// run does the checks on the rings, cheapest question first.
func (v *validator) run() error {
	if err := v.sweep(); err != nil {
		return err
	}
	if err := v.checkOrientation(); err != nil {
		return err
	}
	if !v.nested() {
		// Find the problem and name it.
		if err := v.checkHoles(); err != nil {
			return err
		}
		if err := v.checkOverlap(); err != nil {
			return err
		}
	}
	if v.disc != nil {
		return v.disc
	}
	return nil
}

func (v *validator) problem(r int, vertex int, at Point, p Problem) *InputError {
	return &InputError{Op: v.op, Ring: v.rings[r].num, Vertex: vertex, Problem: p, At: at, Err: ErrInvalid}
}

// dedupeRing removes consecutive repeated points (and a last point equal to
// the first), keeping the index of each kept point.
func dedupeRing(r Ring) (pts []Point, orig []int) {
	for i, q := range r {
		if len(pts) > 0 && pts[len(pts)-1] == q {
			continue
		}
		pts = append(pts, q)
		orig = append(orig, i)
	}
	for len(pts) > 1 && pts[len(pts)-1] == pts[0] {
		pts, orig = pts[:len(pts)-1], orig[:len(orig)-1]
	}
	return pts, orig
}

func (v *validator) addRing(r Ring, poly int, hole bool, num int) error {
	pts, orig := dedupeRing(r)
	ri := len(v.rings)
	v.rings = append(v.rings, vring{pts: pts, orig: orig, poly: poly, hole: hole, num: num, bound: BoundsOf(pts...)})
	if len(pts) < 3 {
		at, vx := Point{}, -1
		if len(r) > 0 {
			at, vx = r[0], 0
		}
		return v.problem(ri, vx, at, TooFewPoints)
	}
	a, b := pts[0], pts[1]
	flat := true
	for _, q := range pts[2:] {
		if v.w.orient(a, b, q) != Collinear {
			flat = false
			break
		}
	}
	if flat {
		return v.problem(ri, orig[0], a, TooFewPoints)
	}
	for i := range pts {
		p, q := pts[i], pts[(i+1)%len(pts)]
		if lexLess(q, p) {
			p, q = q, p
		}
		v.edges = append(v.edges, vedge{a: p, b: q, ring: int32(ri), i: int32(i)})
	}
	return nil
}

// vertexAt returns the caller's vertex index to report for edge e at p:
// the end of e at p, or e's first vertex when p is inside e.
func (v *validator) vertexAt(e int32, p Point) int {
	ed := &v.edges[e]
	r := &v.rings[ed.ring]
	i := int(ed.i)
	if j := (i + 1) % len(r.pts); r.pts[j] == p {
		return r.orig[j]
	}
	return r.orig[i]
}

// crossErr reports edges e1 and e2 crossing (or overlapping, when
// overlap is set) at p.
func (v *validator) crossErr(e1, e2 int32, p Point, overlap bool) error {
	r1, r2 := v.edges[e1].ring, v.edges[e2].ring
	if v.rings[r2].num < v.rings[r1].num {
		e1, e2, r1, r2 = e2, e1, r2, r1
	}
	prob := RingsCross
	switch {
	case r1 == r2:
		prob = SelfIntersection
	case !overlap && v.rings[r1].poly != v.rings[r2].poly:
		prob = PolygonsOverlap
	}
	return v.problem(int(r1), v.vertexAt(e1, p), p, prob)
}

// sweep moves a sweep line over every vertex in lexLess order. It stops
// at the first crossing, shared edge or self-touch, and records touch
// points between rings in the union-find for the connectivity check.
func (v *validator) sweep() error {
	evs := make([]Point, 0, len(v.edges))
	for i := range v.rings {
		evs = append(evs, v.rings[i].pts...)
	}
	slices.SortFunc(evs, lexCmp)
	evs = slices.Compact(evs)
	slices.SortFunc(v.edges, func(x, y vedge) int { return lexCmp(x.a, y.a) })
	v.uf = make([]int32, len(v.rings))
	for i := range v.uf {
		v.uf[i] = int32(i)
	}
	v.under = slices.Repeat([]int32{notMet}, len(v.rings))
	var status sweepList
	next := 0
	for _, p := range evs {
		lo, hi, steps := v.meet(&status, p)
		at := v.at
		down, hasDown := status.before(lo)
		up, hasUp := status.at(hi)
		first := next
		for next < len(v.edges) && v.edges[next].a == p {
			next++
		}
		steps += len(at) + next - first
		if err := v.w.spend(steps); err != nil {
			return err
		}

		hs := v.hs[:0]
		for _, id := range at {
			e := &v.edges[id]
			hs = append(hs, vhalf{e.a, e.ring, id})
			if e.b != p {
				hs = append(hs, vhalf{e.b, e.ring, id})
			}
		}
		for k := first; k < next; k++ {
			hs = append(hs, vhalf{v.edges[k].b, v.edges[k].ring, int32(k)})
		}
		v.hs = hs
		if err := v.atPoint(p, hs); err != nil {
			return err
		}

		// New status between lo and hi.
		v.leave(p, first, next)
		mid := v.mid
		for k, id := range mid {
			ri := v.edges[id].ring
			if v.under[ri] != notMet {
				continue
			}
			v.order = append(v.order, ri)
			switch {
			case k > 0:
				v.under[ri] = mid[k-1]
			case hasDown:
				v.under[ri] = down
			default:
				v.under[ri] = -1
			}
		}
		moved := status.replace(lo, hi, mid)
		if err := v.w.spend(moved/moveBatch + len(mid) + len(mid)*bitLen(len(mid))); err != nil {
			return err
		}

		// Edges that became neighbours must not cross.
		check := func(i, j int32) error {
			e1, e2 := &v.edges[i], &v.edges[j]
			if v.w.properCross(e1.a, e1.b, e2.a, e2.b) {
				at := Segment{e1.a, e1.b}.Intersect(Segment{e2.a, e2.b}).P
				return v.crossErr(i, j, at, false)
			}
			return nil
		}
		if n := len(mid); n > 0 {
			if hasDown {
				if err := check(down, mid[0]); err != nil {
					return err
				}
			}
			if hasUp {
				if err := check(mid[n-1], up); err != nil {
					return err
				}
			}
		} else if hasDown && hasUp {
			if err := check(down, up); err != nil {
				return err
			}
		}
	}
	return nil
}

// meet finds the edges of the status that contain p and puts them in
// v.at, bottom to top. They are the entries from lo up to hi: p is above
// every edge below them and below every edge above them.
func (v *validator) meet(status *sweepList, p Point) (lo, hi sweepPos, steps int) {
	steps = 1
	lo = status.search(func(id int32) bool {
		steps++
		e := &v.edges[id]
		return e.b == p || v.w.orient(e.a, e.b, p) != CounterClockwise
	})
	v.at = v.at[:0]
	hi = lo
	for id, ok := status.at(hi); ok; id, ok = status.at(hi) {
		e := &v.edges[id]
		if e.b != p && v.w.orient(e.a, e.b, p) != Collinear {
			break
		}
		v.at = append(v.at, id)
		hi = status.next(hi)
	}
	return lo, hi, steps
}

// leave puts in v.mid the edges that go on to the right of p, those of
// v.at that pass through p and the edges first up to next, which start
// there, ordered bottom to top by direction.
func (v *validator) leave(p Point, first, next int) {
	mid := v.mid[:0]
	for _, id := range v.at {
		if v.edges[id].b != p {
			mid = append(mid, id)
		}
	}
	for k := first; k < next; k++ {
		mid = append(mid, int32(k))
	}
	if len(mid) > 1 {
		slices.SortFunc(mid, func(x, y int32) int {
			switch v.w.orient(p, v.edges[x].b, v.edges[y].b) {
			case CounterClockwise:
				return -1
			case Clockwise:
				return 1
			}
			return 0
		})
	}
	v.mid = mid
}

func bitLen(n int) int {
	b := 0
	for ; n > 0; n >>= 1 {
		b++
	}
	return b
}

// atPoint checks the half-edges that meet at event point p.
func (v *validator) atPoint(p Point, hs []vhalf) error {
	if len(hs) == 2 && hs[0].ring == hs[1].ring {
		// A plain vertex: only a spike (the ring doubling back on
		// itself) is wrong.
		if v.w.sameDir(p, hs[0].q, hs[1].q) {
			return v.crossErr(hs[0].e, hs[1].e, p, true)
		}
		return nil
	}
	sortByAngle(v.w, p, hs, func(h vhalf) Point { return h.q })
	for i := range hs {
		j := (i + 1) % len(hs)
		if i != j && v.w.sameDir(p, hs[i].q, hs[j].q) {
			return v.crossErr(hs[i].e, hs[j].e, p, true)
		}
	}
	clear(v.counts)
	for _, h := range hs {
		v.counts[h.ring]++
		if v.counts[h.ring] > 2 {
			return v.problem(int(h.ring), v.vertexAt(h.e, p), p, SelfIntersection)
		}
	}
	// Each ring has two half-edges here. The rings touch without
	// crossing exactly when their pairs nest like brackets around p.
	st := v.stack[:0]
	for _, h := range hs {
		if n := len(st); n > 0 && st[n-1] == h.ring {
			st = st[:n-1]
		} else {
			st = append(st, h.ring)
		}
	}
	v.stack = st
	if len(st) > 0 {
		// Two rings interleave; find one half-edge of each to report.
		a := st[0]
		clear(v.counts)
		for _, r := range st {
			v.counts[r] = 1
		}
		var e1, e2 int32 = -1, -1
		for _, h := range hs {
			if h.ring == a && e1 < 0 {
				e1 = h.e
			}
			if h.ring != a && e2 < 0 && v.counts[h.ring] != 0 {
				e2 = h.e
			}
		}
		return v.crossErr(e1, e2, p, false)
	}

	v.touches++
	if v.touches > v.lim.maxIntersections() {
		return fmt.Errorf("geom: %s: more than %d touch points: %w", v.op, v.lim.maxIntersections(), ErrTooLarge)
	}
	if v.disc != nil {
		return nil
	}
	// Touch graph: a node for p joined to every ring through p. Two
	// rings of one polygon that were already joined close a cycle, which
	// cuts the interior. Components never span polygons.
	clear(v.counts)
	rs := v.stack[:0]
	for _, h := range hs {
		if v.counts[h.ring] == 0 {
			v.counts[h.ring] = 1
			rs = append(rs, h.ring)
		}
	}
	v.stack = rs
	if err := v.w.spend(len(rs)); err != nil {
		return err
	}
	clear(v.counts)
	for _, r := range rs {
		root := v.find(r)
		if v.counts[root] != 0 {
			v.disc = v.problem(int(r), v.vertexAt(v.halfOf(hs, r), p), p, DisconnectedInterior)
			return nil
		}
		v.counts[root] = 1
	}
	clear(v.counts) // the first ring here of each polygon, plus 1
	for _, r := range rs {
		poly := int32(v.rings[r].poly)
		if g := v.counts[poly]; g != 0 {
			v.uf[v.find(r)] = v.find(int32(g - 1))
		} else {
			v.counts[poly] = int(r) + 1
		}
	}
	return nil
}

// halfOf returns the edge of a half-edge of ring r in hs.
func (v *validator) halfOf(hs []vhalf, r int32) int32 {
	for _, h := range hs {
		if h.ring == r {
			return h.e
		}
	}
	return -1
}

func (v *validator) find(r int32) int32 {
	for v.uf[r] != r {
		v.uf[r] = v.uf[v.uf[r]]
		r = v.uf[r]
	}
	return r
}

func (v *validator) checkOrientation() error {
	for i := range v.rings {
		r := &v.rings[i]
		r.orient = Ring(r.pts).Orientation()
		want := CounterClockwise
		if r.hole {
			want = Clockwise
		}
		if r.orient != want {
			lo := 0
			for k, q := range r.pts {
				if q.Y < r.pts[lo].Y || (q.Y == r.pts[lo].Y && q.X < r.pts[lo].X) {
					lo = k
				}
			}
			return v.problem(i, r.orig[lo], r.pts[lo], WrongOrientation)
		}
	}
	return nil
}

// notMet marks a ring in validator.under that the sweep has not reached.
const notMet = -2

// nested reports whether the rings are nested as in a valid
// MultiPolygon: the innermost ring around each hole is its own Outer,
// and the innermost ring around each Outer is a hole, or there is none.
// Then every hole is in its Outer and in no other hole, and no two
// polygons overlap; otherwise one of these is not so. The rings do not
// cross, and each turns the way it should.
//
// A ring starts just above the edge the sweep found under it. It lies
// inside that edge's ring if the inside is above the edge there, and
// otherwise beside it, inside the same ring.
func (v *validator) nested() bool {
	around := make([]int32, len(v.rings)) // the innermost ring around each, or -1
	for _, ri := range v.order {
		in := int32(-1)
		if u := v.under[ri]; u >= 0 {
			e := &v.edges[u]
			s := &v.rings[e.ring]
			// Above an edge is left of a→b.
			if (s.pts[e.i] == e.a) == (s.orient == CounterClockwise) {
				in = e.ring
			} else {
				in = around[e.ring]
			}
		}
		around[ri] = in
		r := &v.rings[ri]
		if r.hole {
			if in < 0 || v.rings[in].hole || v.rings[in].poly != r.poly {
				return false
			}
		} else if in >= 0 && !v.rings[in].hole {
			return false
		}
	}
	return true
}

// checkHoles checks that every hole lies inside its Outer and inside no
// other hole.
func (v *validator) checkHoles() error {
	var holes []RTreeEntry[int32]
	outer := map[int]int{}
	for i := range v.rings {
		r := &v.rings[i]
		if r.hole {
			holes = append(holes, RTreeEntry[int32]{Box: r.bound, Value: int32(i)})
		} else {
			outer[r.poly] = i
		}
	}
	if len(holes) == 0 {
		return nil
	}
	for _, h := range holes {
		in, vx, err := v.inside(int(h.Value), outer[v.rings[h.Value].poly])
		if err != nil {
			return err
		}
		if !in {
			r := &v.rings[h.Value]
			return v.problem(int(h.Value), r.orig[vx], r.pts[vx], HoleOutside)
		}
	}
	tree := NewRTree(holes)
	for _, h := range holes {
		r := &v.rings[h.Value]
		for g := range tree.covering(r.bound, v.w) {
			if g == h.Value || v.rings[g].poly != r.poly {
				continue
			}
			in, vx, err := v.inside(int(h.Value), int(g))
			if err != nil {
				return err
			}
			if in {
				return v.problem(int(h.Value), r.orig[vx], r.pts[vx], NestedHole)
			}
		}
	}
	return nil
}

// checkOverlap checks that no two polygons of a MultiPolygon overlap.
// Their rings do not cross (the sweep checked), so two polygons overlap
// exactly when one's Outer lies inside the other's Outer and inside none
// of the other's holes.
func (v *validator) checkOverlap() error {
	var outers []RTreeEntry[int32]
	var holes []RTreeEntry[int32]
	for i := range v.rings {
		r := &v.rings[i]
		if r.hole {
			holes = append(holes, RTreeEntry[int32]{Box: r.bound, Value: int32(i)})
		} else {
			outers = append(outers, RTreeEntry[int32]{Box: r.bound, Value: int32(i)})
		}
	}
	if len(outers) < 2 {
		return nil
	}
	holeTree := NewRTree(holes)
	tree := NewRTree(outers)
	for _, o := range outers {
		r := &v.rings[o.Value]
		for g := range tree.covering(r.bound, v.w) {
			if g == o.Value {
				continue
			}
			// Is r inside polygon g's region?
			in, vx, err := v.inside(int(o.Value), int(g))
			if err != nil || !in {
				if err != nil {
					return err
				}
				continue
			}
			covered := false
			for h := range holeTree.covering(r.bound, v.w) {
				if v.rings[h].poly != v.rings[g].poly {
					continue
				}
				if covered, _, err = v.inside(int(o.Value), int(h)); err != nil {
					return err
				}
				if covered {
					break
				}
			}
			if !covered {
				return v.problem(int(o.Value), r.orig[vx], r.pts[vx], PolygonsOverlap)
			}
		}
	}
	return nil
}

// inside reports whether ring r lies inside the region ring s encloses.
// The rings are simple, distinct, do not cross and share no edge. vx is
// the index in r.pts of the vertex that decided.
func (v *validator) inside(r, s int) (in bool, vx int, err error) {
	R, S := &v.rings[r], &v.rings[s]
	if !S.bound.ContainsRect(R.bound) {
		return false, 0, nil
	}
	ix := v.index(s)
	for k, p := range R.pts {
		loc, err := ix.locate(p, v.w)
		if err != nil {
			return false, 0, err
		}
		switch loc {
		case Inside:
			return true, k, nil
		case Outside:
			return false, k, nil
		}
	}
	// Every vertex of r lies on s: look along r's edges from them.
	for k, p := range R.pts {
		loc, err := ix.cone(p, R.pts[(k+1)%len(R.pts)], S.orient, v.w)
		if err != nil {
			return false, 0, err
		}
		switch loc {
		case Inside:
			return true, k, nil
		case Outside:
			return false, k, nil
		}
	}
	return false, 0, nil
}

func (v *validator) index(s int) *ringIndex {
	S := &v.rings[s]
	if S.idx == nil {
		S.idx = newRingIndex(S.pts)
		S.idx.orient = v.w.orient
	}
	return S.idx
}

// ringIndex answers exact point-in-ring questions for one ring in
// O(log n + k) with an R-tree of its edges.
type ringIndex struct {
	pts    []Point
	tree   *RTree[int32]
	maxX   float64
	orient func(a, b, c Point) Orientation // Orient, or orientG for grid rings
}

func (ix *ringIndex) on(a, b, p Point) bool {
	return ix.orient(a, b, p) == Collinear && inBox(a, b, p)
}

func newRingIndex(pts []Point) *ringIndex {
	es := make([]RTreeEntry[int32], len(pts))
	maxX := pts[0].X
	for i, a := range pts {
		b := pts[(i+1)%len(pts)]
		es[i] = RTreeEntry[int32]{Box: BoundsOf(a, b), Value: int32(i)}
		maxX = max(maxX, a.X)
	}
	return &ringIndex{pts: pts, tree: NewRTree(es), maxX: maxX, orient: Orient}
}

// locate is [Ring.Locate] with the R-tree: only edges that meet the ray
// from p to the right can change the winding number.
func (ix *ringIndex) locate(p Point, w *budget) (Location, error) {
	if p.X > ix.maxX {
		return Outside, nil
	}
	if err := w.spend(nodeCost * bitLen(len(ix.pts))); err != nil {
		return Outside, err // the way down the tree
	}
	n := 0
	for _, i := range ix.tree.Search(Rect{Min: p, Max: Point{ix.maxX, p.Y}}) {
		if err := w.spend(1); err != nil {
			return Outside, err
		}
		a, b := ix.pts[i], ix.pts[(int(i)+1)%len(ix.pts)]
		if ix.on(a, b, p) {
			return Boundary, nil
		}
		if a.Y <= p.Y {
			if b.Y > p.Y && ix.orient(a, b, p) == CounterClockwise {
				n++
			}
		} else if b.Y <= p.Y && ix.orient(a, b, p) == Clockwise {
			n--
		}
	}
	if n != 0 {
		return Inside, nil
	}
	return Outside, nil
}

// cone returns where the points just after p on the segment p→q lie
// relative to the region the ring encloses, given that p lies on the
// ring and the ring turns orient. Boundary means the segment runs along
// the ring.
func (ix *ringIndex) cone(p, q Point, orient Orientation, bud *budget) (Location, error) {
	n := len(ix.pts)
	var u, w Point
	found := false
	if err := bud.spend(nodeCost * bitLen(len(ix.pts))); err != nil {
		return Outside, err
	}
	for _, i := range ix.tree.Search(Rect{Min: p, Max: p}) {
		if err := bud.spend(1); err != nil {
			return Outside, err
		}
		a, b := ix.pts[i], ix.pts[(int(i)+1)%n]
		switch {
		case a == p:
			u, w = ix.pts[(int(i)+n-1)%n], b
		case b == p:
			u, w = a, ix.pts[(int(i)+2)%n]
		case ix.on(a, b, p):
			u, w = a, b
		default:
			continue
		}
		found = true
		break
	}
	if !found {
		return Outside, nil
	}
	if orient == Clockwise {
		u, w = w, u
	}
	same := func(x Point) bool { return upperHalf(p, q) == upperHalf(p, x) && ix.orient(p, q, x) == Collinear }
	if same(u) || same(w) {
		return Boundary, nil
	}
	l1, l2 := ix.orient(u, p, q) == CounterClockwise, ix.orient(p, w, q) == CounterClockwise
	var in bool
	switch ix.orient(u, p, w) {
	case CounterClockwise:
		in = l1 && l2
	case Clockwise:
		in = l1 || l2
	default:
		in = l1
	}
	if in {
		return Inside, nil
	}
	return Outside, nil
}
