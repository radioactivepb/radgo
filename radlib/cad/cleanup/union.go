package cleanup

import (
	"math"
	"sort"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// DefaultMaxUnionEdges is the most edges [UnionRings] works on; larger
// inputs return ok false. Splitting edges at T-junctions compares every
// edge with every vertex, so the work grows with the square of this.
const DefaultMaxUnionEdges = 4000

// UnionRings merges polygons that tile a region (sharing edges, as plotter
// drivers cut filled shapes) into the region's outline loops: shared edges
// cancel, the remaining edges are chained into loops. Edges are split at
// vertices lying on them first, so T-junctions cancel too. ok is false if
// the boundary cannot be chained cleanly, which includes an eps that is not
// positive and finite, a coordinate that is not finite, and coordinates
// too large for eps to resolve.
//
// eps is a distance in drawing units: points within it are the same.
// Rings are open (the last point is not repeated; a repeated one is
// ignored) and may run either way; rings of fewer than three points are
// skipped. Each loop is a new slice of points with collinear vertices
// removed and the first point not repeated: a vertex is removed only
// while every point dropped between two kept vertices stays within eps of
// the segment joining them, so a finely drawn curve keeps its shape, and
// a loop that lies within eps of a single segment (flat or smaller than
// eps) is left out. Loops are oriented by nesting: a loop inside an even
// number of other loops is an outer boundary and runs counter-clockwise,
// one inside an odd number is a hole and runs clockwise (y up). For tiles
// this is the side the region lies on; rings that do not share edges but
// nest, such as an outline and its hole given as two rings, come out as
// an even-odd fill would draw them. More than
// [DefaultMaxUnionEdges] edges in all return ok false. rings is not
// modified.
func UnionRings(rings [][]drawing.Point, eps float64) (loops [][]drawing.Point, ok bool) {
	if !(eps > 0) || math.IsInf(eps, 0) {
		return nil, false
	}
	type edge struct{ a, b drawing.Point }
	var edges []edge
	var verts []drawing.Point
	for _, r := range rings {
		if len(r) < 3 {
			continue
		}
		if len(edges)+len(r) > DefaultMaxUnionEdges {
			return nil, false
		}
		for _, p := range r {
			// Edges are matched by rounding to eps, which needs the
			// result to fit an int64.
			if !finite(p.X, p.Y) || math.Abs(p.X/eps) > 1<<60 || math.Abs(p.Y/eps) > 1<<60 {
				return nil, false
			}
		}
		// Points within eps are the same: merge runs of them, so a
		// finely drawn ring keeps edges longer than eps (shorter ones
		// are skipped below).
		rr := make([]drawing.Point, 0, len(r))
		for _, p := range r {
			if len(rr) == 0 || p.Dist(rr[len(rr)-1]) > eps {
				rr = append(rr, p)
			}
		}
		for len(rr) > 1 && rr[len(rr)-1].Dist(rr[0]) <= eps {
			rr = rr[:len(rr)-1]
		}
		if len(rr) < 3 {
			continue
		}
		if ringArea(rr) < 0 { // make every ring counter-clockwise
			reversePoints(rr)
		}
		for i := range rr {
			edges = append(edges, edge{rr[i], rr[(i+1)%len(rr)]})
		}
		verts = append(verts, rr...)
	}
	if len(edges) > DefaultMaxUnionEdges {
		return nil, false
	}
	// split edges at foreign vertices on them
	var split []edge
	for _, e := range edges {
		d := e.b.Sub(e.a)
		l := d.Len()
		if l <= eps {
			continue
		}
		var ts []float64
		for _, v := range verts {
			w := v.Sub(e.a)
			t := w.Dot(d) / (l * l)
			if t*l <= eps || (1-t)*l <= eps {
				continue
			}
			if math.Abs(w.Cross(d))/l <= eps {
				ts = append(ts, t)
			}
		}
		if len(ts) == 0 {
			split = append(split, e)
			continue
		}
		sort.Float64s(ts)
		prev := e.a
		for _, t := range ts {
			p := e.a.Add(d.Scale(t))
			if p.Dist(prev) > eps {
				split = append(split, edge{prev, p})
				prev = p
			}
		}
		if e.b.Dist(prev) > eps {
			split = append(split, edge{prev, e.b})
		}
	}
	// cancel opposite pairs
	alive := make([]bool, len(split))
	for i := range alive {
		alive[i] = true
	}
	q := func(p drawing.Point) [2]int64 {
		return [2]int64{int64(math.Round(p.X / eps)), int64(math.Round(p.Y / eps))}
	}
	type k4 [4]int64
	byKey := map[k4][]int{}
	for i, e := range split {
		a, b := q(e.a), q(e.b)
		byKey[k4{a[0], a[1], b[0], b[1]}] = append(byKey[k4{a[0], a[1], b[0], b[1]}], i)
	}
	for i, e := range split {
		if !alive[i] {
			continue
		}
		a, b := q(e.a), q(e.b)
		for _, j := range byKey[k4{b[0], b[1], a[0], a[1]}] {
			if alive[j] && j != i {
				alive[i], alive[j] = false, false
				break
			}
		}
	}
	// chain remaining edges
	from := map[[2]int64][]int{}
	n := 0
	for i, e := range split {
		if alive[i] {
			from[q(e.a)] = append(from[q(e.a)], i)
			n++
		}
	}
	for n > 0 {
		start := -1
		for i := range split {
			if alive[i] {
				start = i
				break
			}
		}
		var loop []drawing.Point
		cur := start
		for steps := 0; ; steps++ {
			if steps > len(split) {
				return nil, false
			}
			alive[cur] = false
			n--
			loop = append(loop, split[cur].a)
			next := -1
			for _, j := range from[q(split[cur].b)] {
				if alive[j] {
					next = j
					break
				}
			}
			if next < 0 {
				if q(split[cur].b) != q(split[start].a) {
					return nil, false
				}
				break
			}
			cur = next
		}
		if clean := simplifyLoop(loop, eps); clean != nil {
			loops = append(loops, clean)
		}
	}
	orientByNesting(loops, eps)
	return loops, true
}

// ringArea returns the signed area of a ring, positive counter-clockwise.
func ringArea(r []drawing.Point) float64 {
	a := 0.0
	for i := range r {
		p, q := r[i], r[(i+1)%len(r)]
		a += p.X*q.Y - q.X*p.Y
	}
	return a / 2
}

// simplifyLoop removes vertices from a closed loop while every removed
// point lies within eps of the segment joining the kept vertices on each
// side. It returns nil if fewer than three vertices would remain.
func simplifyLoop(loop []drawing.Point, eps float64) []drawing.Point {
	n := len(loop)
	if n < 3 {
		return nil
	}
	// Start at the vertex farthest from loop[0]: a vertex of the convex
	// hull, so a real corner whenever the loop has any.
	s := 0
	for i, p := range loop {
		if p.Dist(loop[0]) > loop[s].Dist(loop[0]) {
			s = i
		}
	}
	at := func(i int) drawing.Point { return loop[(s+i)%n] }
	// fits reports whether the points strictly between a and b (indices
	// from s, b > a) are within eps of the segment from a to b.
	fits := func(a, b int) bool {
		for k := a + 1; k < b; k++ {
			if segPointDist(at(k), at(a), at(b)) > eps {
				return false
			}
		}
		return true
	}
	kept := []int{0}
	a := 0
	for j := 2; j <= n; j++ {
		if !fits(a, j) {
			a = j - 1
			kept = append(kept, a)
		}
	}
	// The start vertex may itself be collinear with its kept neighbours.
	if m := len(kept); m > 3 && fits(kept[m-1], n+kept[1]) {
		kept = kept[1:]
	}
	if len(kept) < 3 {
		return nil
	}
	// Start the result at the kept vertex that comes first in loop, as
	// the chain was walked.
	first := 0
	for i, k := range kept {
		if (s+k)%n < (s+kept[first])%n {
			first = i
		}
	}
	out := make([]drawing.Point, 0, len(kept))
	for i := range kept {
		out = append(out, at(kept[(first+i)%len(kept)]))
	}
	return out
}

// segPointDist is the distance from p to the segment from a to b.
func segPointDist(p, a, b drawing.Point) float64 {
	d := b.Sub(a)
	l2 := d.Dot(d)
	if l2 == 0 {
		return p.Dist(a)
	}
	t := max(0, min(1, p.Sub(a).Dot(d)/l2))
	return p.Dist(a.Add(d.Scale(t)))
}

// orientByNesting makes each loop run counter-clockwise if it lies inside
// an even number of the other loops and clockwise if odd. A loop none of
// whose vertices is clear of the other loops by more than eps keeps its
// direction.
func orientByNesting(loops [][]drawing.Point, eps float64) {
	if len(loops) < 2 {
		for _, l := range loops {
			if ringArea(l) < 0 {
				reversePoints(l)
			}
		}
		return
	}
	for i, l := range loops {
		depth := -1
		for _, p := range l {
			clear, d := true, 0
			for j, o := range loops {
				if j == i {
					continue
				}
				if ringDistance(p, o) <= eps {
					clear = false
					break
				}
				if pointInRing(p, o) {
					d++
				}
			}
			if clear {
				depth = d
				break
			}
		}
		if depth < 0 {
			continue
		}
		if (ringArea(l) < 0) == (depth%2 == 0) {
			reversePoints(l)
		}
	}
}

func ringDistance(p drawing.Point, r []drawing.Point) float64 {
	d := math.Inf(1)
	for i := range r {
		d = min(d, segPointDist(p, r[i], r[(i+1)%len(r)]))
	}
	return d
}

// pointInRing reports whether p is inside the ring by the even-odd rule.
func pointInRing(p drawing.Point, r []drawing.Point) bool {
	in := false
	for i := range r {
		a, b := r[i], r[(i+1)%len(r)]
		if (a.Y > p.Y) != (b.Y > p.Y) && p.X < a.X+(p.Y-a.Y)*(b.X-a.X)/(b.Y-a.Y) {
			in = !in
		}
	}
	return in
}

func reversePoints(p []drawing.Point) {
	for i, j := 0, len(p)-1; i < j; i, j = i+1, j-1 {
		p[i], p[j] = p[j], p[i]
	}
}
