package geom

import (
	"cmp"
	"slices"
)

// Triangulate splits p into triangles that cover it exactly: they do not
// overlap, and together they are p's area less its holes. It adds no
// points and rounds nothing.
//
// The result is an indexed mesh. pts holds p's vertices in order, Outer's
// and then each hole's, repeats included, so an index into pts also finds
// the caller's data for that vertex. Each entry of tris holds three
// indices into pts and turns counter-clockwise, with an area above zero.
// Every vertex of p is a corner of a triangle, also one in the middle of a
// straight side, and no triangle has a corner of another inside a side, so
// the mesh has no T-junctions. Where vertices of p coincide (rings that
// touch, repeated points), the triangles use the lowest index. For n
// vertices and h holes there are at most n + 2h − 2 triangles.
//
// p must be valid as [Polygon.Validate] defines it; otherwise the error is
// the one Validate returns: an [*InputError] wrapping [ErrInvalid] or
// [ErrNonFinite]. [Clean] turns other rings into valid polygons. The error
// wraps [ErrTooLarge] when p has more vertices or touch points than lim
// allows, or when the check and the triangulation together take more
// than MaxWork steps (nil lim means the defaults). pts and tris are nil
// with an error, and for the zero Polygon.
//
// The order of the triangles is unspecified, but the result is the same on
// every platform: only exact predicates decide it. The triangles
// are not chosen for their shape, so many can be long and thin. That is
// fine for filling and for flat faces of a mesh, less so for
// interpolating values. Triangulate takes O(n log n) comparisons.
//
// Experimental: new in 0.4.
func (p Polygon) Triangulate(lim *Limits) (pts []Point, tris [][3]int, err error) {
	v, err := validated("Triangulate", MultiPolygon{p}, lim)
	if err != nil || len(v.edges) == 0 {
		return nil, nil, err
	}
	for _, r := range (MultiPolygon{p}).Rings() {
		pts = append(pts, r...)
	}
	t := &triangulator{
		validator: v,
		pts:       pts,
		tris:      make([][3]int, 0, len(v.edges)+2*len(p.Holes)-2),
		chains:    make([]int32, len(v.edges)),
	}
	if err := t.run(); err != nil {
		return nil, nil, err
	}
	return pts, t.tris, nil
}

// triangulator sweeps a line over a valid polygon from left to right (in
// lexLess order) and cuts off triangles as it goes (Hertel and Mehlhorn,
// "Fast triangulation of simple polygons", 1983).
//
// Where the polygon's inside lies between two neighbours on the sweep
// line, the part of it that has no triangles yet is bounded on the left by
// a chain of vertices from the lower edge to the upper edge. No vertex
// lies between the chain and the sweep line. Bottom to top, a chain turns
// left or goes straight at each inner vertex, and it runs right up to its
// last vertex met and left after that. DESIGN.md has the proof.
type triangulator struct {
	*validator
	pts    []Point
	tris   [][3]int
	nodes  []chainNode
	chains []int32 // per edge with the inside above it: its chain's rightmost node
}

// chainNode is a vertex on a chain. A chain is known by its rightmost
// node: from there it is walked down with below or up with above, and
// never back, so a node that two chains share needs no copy. Nodes do not
// change once made.
type chainNode struct {
	pt           int   // index in triangulator.pts
	below, above int32 // the next nodes down and up the chain, or noNode
}

const noNode = -1

func (t *triangulator) node(pt int, below, above int32) int32 {
	t.nodes = append(t.nodes, chainNode{pt, below, above})
	return int32(len(t.nodes) - 1)
}

func (t *triangulator) run() error {
	order := make([]int, len(t.pts))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(i, j int) int {
		if c := lexCmp(t.pts[i], t.pts[j]); c != 0 {
			return c
		}
		return cmp.Compare(i, j)
	})
	var status sweepList
	next := 0
	for k, pt := range order {
		p := t.pts[pt]
		if k > 0 && t.pts[order[k-1]] == p {
			continue
		}
		lo, hi, steps := t.meet(&status, p)
		first := next
		for next < len(t.edges) && t.edges[next].a == p {
			next++
		}
		t.leave(p, first, next)
		down, ok := status.before(lo)
		if !ok {
			down = -1
		}
		steps += len(t.at) + len(t.mid)*(1+bitLen(len(t.mid)))
		if err := t.w.spend(steps); err != nil {
			return err
		}
		if err := t.w.spend(t.vertex(pt, down)); err != nil {
			return err
		}
		if err := t.w.spend(status.replace(lo, hi, t.mid) / moveBatch); err != nil {
			return err
		}
	}
	return nil
}

// fills reports whether the inside of the polygon is just above edge e:
// Outer turns counter-clockwise and holes clockwise, so it is on the left
// of every ring.
func (t *triangulator) fills(e int32) bool {
	ed := &t.edges[e]
	return t.rings[ed.ring].pts[ed.i] == ed.a
}

// vertex moves the sweep line over vertex pt. The edges in t.at reach it
// from the left, those in t.mid leave it to the right, and down is the
// edge below it, or -1. It returns the steps taken.
func (t *triangulator) vertex(pt int, down int32) (steps int) {
	// The spaces that end here: below the first edge of at, between two
	// of them, and above the last. With no edges in at, the vertex lies
	// in the middle of one space, which it cuts in two.
	n := len(t.tris)
	below, above := int32(noNode), int32(noNode) // what is left of the outer two
	under := down
	for k := 0; k <= len(t.at); k++ {
		if under >= 0 && t.fills(under) {
			b, a := t.fan(t.chains[under], pt)
			steps += 4
			if k == 0 {
				below = b
			}
			if k == len(t.at) {
				above = a
			}
		}
		if k < len(t.at) {
			under = t.at[k]
		}
	}
	steps += len(t.tris) - n

	// The spaces that begin here. pt is the rightmost vertex of all.
	if len(t.mid) == 0 {
		if below != noNode {
			t.chains[down] = t.node(pt, below, above) // the outer two are one again
		}
		return steps
	}
	if below != noNode {
		t.chains[down] = t.node(pt, below, noNode)
	}
	for k, id := range t.mid {
		if !t.fills(id) {
			continue
		}
		up := int32(noNode)
		if k == len(t.mid)-1 {
			up = above
		}
		t.chains[id] = t.node(pt, noNode, up)
	}
	return steps
}

// fan makes the triangles between pt, on the sweep line, and the edges it
// sees of the chain with rightmost node m. It returns the lowest and the
// highest node that pt sees: from the first down and from the second up,
// the chain remains. Where an edge of the polygon ends at pt, pt sees all
// of the chain on that side.
func (t *triangulator) fan(m int32, pt int) (lo, hi int32) {
	p := t.pts[pt]
	// pt sees the edge from a up to b when it is strictly right of it.
	sees := func(a, b int32) bool {
		i, j := t.nodes[a].pt, t.nodes[b].pt
		if t.w.orient(t.pts[i], p, t.pts[j]) != CounterClockwise {
			return false
		}
		t.tris = append(t.tris, [3]int{i, pt, j})
		return true
	}
	lo, hi = m, m
	for a := t.nodes[lo].below; a != noNode && sees(a, lo); a = t.nodes[lo].below {
		lo = a
	}
	for b := t.nodes[hi].above; b != noNode && sees(hi, b); b = t.nodes[hi].above {
		hi = b
	}
	return lo, hi
}
