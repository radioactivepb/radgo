package cleanup

import (
	"math"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// DefaultMaxUnionEdges is the most edges [UnionRings] works on; larger
// inputs return ok false. Splitting edges at T-junctions compares every
// edge with every vertex, so the work grows with the square of this.
const DefaultMaxUnionEdges = 4000

// UnionRings merges polygons that tile a region (sharing edges, as plotter
// drivers cut filled shapes) into the region's outline loops: shared edges
// cancel, the remaining edges are chained into loops. Edges are split at
// vertices lying on them first, so T-junctions cancel too. ok is false if
// the boundary cannot be chained cleanly.
func UnionRings(rings [][]drawing.Point, eps float64) (loops [][]drawing.Point, ok bool) {
	type edge struct{ a, b drawing.Point }
	var edges []edge
	var verts []drawing.Point
	for _, r := range rings {
		if len(r) < 3 {
			continue
		}
		rr := r
		if ringArea(r) < 0 { // make every ring counter-clockwise
			rr = make([]drawing.Point, len(r))
			for i := range r {
				rr[i] = r[len(r)-1-i]
			}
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
		// sort ts
		for i := 1; i < len(ts); i++ {
			for j := i; j > 0 && ts[j] < ts[j-1]; j-- {
				ts[j], ts[j-1] = ts[j-1], ts[j]
			}
		}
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
		// drop collinear vertices
		var clean []drawing.Point
		for i := range loop {
			p0, p1, p2 := loop[(i+len(loop)-1)%len(loop)], loop[i], loop[(i+1)%len(loop)]
			if math.Abs(p1.Sub(p0).Cross(p2.Sub(p1))) > eps*p2.Dist(p0) {
				clean = append(clean, p1)
			}
		}
		if len(clean) >= 3 {
			loops = append(loops, clean)
		}
	}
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
