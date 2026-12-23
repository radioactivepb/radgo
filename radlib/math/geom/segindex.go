package geom

import (
	"math"
	"slices"
)

// segIndex finds the segments that may cross a given one. It is a binary
// tree of the segments, and each node bounds its segments twice: by an
// upright box, and by the strip they lie in along their own main
// direction. The boxes of long parallel diagonal segments (a hatch) all
// overlap; their strips do not, so a search stays short whichever way
// the input is turned.
//
// Grid coordinates only: magnitudes at most 2^50.
type segIndex struct {
	items []segItem
	nodes []segNode
	slack float64 // more than two projections can be wrong by together
}

type segItem struct {
	a, b Point
	id   int32
}

type segNode struct {
	box         Rect
	normal      Point   // unit normal of the strip, rounded
	lo, hi      float64 // the segments' projections on normal
	first, last int32   // items of a leaf; last is 0 for an inner node
	left, right int32
}

// segLeaf is the most segments in a leaf.
const segLeaf = 8

func newSegIndex(segs []iseg, w *budget) (*segIndex, error) {
	ix := &segIndex{items: make([]segItem, len(segs))}
	m := 0.0
	for i, s := range segs {
		ix.items[i] = segItem{s.a, s.b, int32(i)}
		m = max(m, math.Abs(s.a.X), math.Abs(s.a.Y), math.Abs(s.b.X), math.Abs(s.b.Y))
	}
	// A projection is two rounded products and a rounded sum of at most
	// 2m, so it is off by at most 4·epsilon·m.
	ix.slack = 16 * epsilon * m
	ix.nodes = make([]segNode, 0, len(segs)/2+1)
	if len(segs) > 0 {
		if _, err := ix.build(0, len(segs), w); err != nil {
			return nil, err
		}
	}
	return ix, nil
}

// project returns p·n without fusing.
func project(p, n Point) float64 { return float64(p.X*n.X) + float64(p.Y*n.Y) }

// mainDirection returns a unit vector along the length-weighted mean
// direction of the segments, where opposite directions are the same:
// the mean of the vectors at twice the angle, halved again.
func mainDirection(items []segItem) Point {
	var sx, sy float64
	for i := range items {
		it := &items[i]
		dx, dy := it.b.X-it.a.X, it.b.Y-it.a.Y
		l := math.Sqrt(float64(dx*dx) + float64(dy*dy))
		sx += float64((dx-dy)*(dx+dy)) / l
		sy += float64(2*dx*dy) / l
	}
	r := math.Sqrt(float64(sx*sx) + float64(sy*sy))
	d := Point{r + sx, sy}
	if sx < 0 {
		d = Point{sy, r - sx}
	}
	if d = unit(d); d == (Point{}) {
		return Point{1, 0}
	}
	return d
}

// build makes the node of items[lo:hi] and returns its number.
func (ix *segIndex) build(lo, hi int, w *budget) (int32, error) {
	items := ix.items[lo:hi]
	if err := w.spend(len(items)); err != nil {
		return 0, err
	}
	dir := mainDirection(items)
	nd := segNode{normal: Point{-dir.Y, dir.X}}
	// Along each axis: the bounds of all segments, the range of their
	// middles (times 2) and the sum of their widths.
	axes := [4]Point{{1, 0}, {0, 1}, nd.normal, dir}
	type extent struct{ lo, hi, midLo, midHi, midSum, width float64 }
	var ext [4]extent
	for k := range ext {
		ext[k] = extent{lo: math.Inf(1), hi: math.Inf(-1), midLo: math.Inf(1), midHi: math.Inf(-1)}
	}
	for i := range items {
		it := &items[i]
		for k := range axes {
			p, q := project(it.a, axes[k]), project(it.b, axes[k])
			if p > q {
				p, q = q, p
			}
			e := &ext[k]
			e.lo, e.hi = min(e.lo, p), max(e.hi, q)
			e.midLo, e.midHi = min(e.midLo, p+q), max(e.midHi, p+q)
			e.midSum += p + q
			e.width += q - p
		}
	}
	nd.box = Rect{Point{ext[0].lo, ext[1].lo}, Point{ext[0].hi, ext[1].hi}}
	nd.lo, nd.hi = ext[2].lo, ext[2].hi
	at := int32(len(ix.nodes))
	if len(items) <= segLeaf {
		nd.first, nd.last = int32(lo), int32(hi)
		ix.nodes = append(ix.nodes, nd)
		return at, nil
	}
	ix.nodes = append(ix.nodes, nd)

	// Cut across the axis along which the middles are spread the most
	// for the segments' width, so that the halves overlap little.
	best := 0
	for k := 1; k < len(axes); k++ {
		e, b := &ext[k], &ext[best]
		if float64((e.midHi-e.midLo)*b.width) > float64((b.midHi-b.midLo)*e.width) {
			best = k
		}
	}
	axis := axes[best]
	mid := func(it *segItem) float64 { return project(it.a, axis) + project(it.b, axis) }
	mean := ext[best].midSum / float64(len(items))
	cut := 0
	for i := range items {
		if mid(&items[i]) < mean {
			items[i], items[cut] = items[cut], items[i]
			cut++
		}
	}
	if min(cut, len(items)-cut) < len(items)/8 {
		// The mean cuts too few off: cut at the median.
		if err := w.spend(len(items) * bitLen(len(items))); err != nil {
			return 0, err
		}
		slices.SortFunc(items, func(x, y segItem) int {
			switch p, q := mid(&x), mid(&y); {
			case p < q:
				return -1
			case p > q:
				return 1
			}
			return int(x.id) - int(y.id)
		})
		cut = len(items) / 2
	}
	left, err := ix.build(lo, lo+cut, w)
	if err != nil {
		return 0, err
	}
	right, err := ix.build(lo+cut, hi, w)
	if err != nil {
		return 0, err
	}
	ix.nodes[at].left, ix.nodes[at].right = left, right
	return at, nil
}

// search calls f for the number of every segment after i whose box
// overlaps that of segment i = ab, leaving out some that certainly do
// not meet it. It spends a step per node; f spends what it does with a
// segment.
func (ix *segIndex) search(i int32, a, b Point, w *budget, f func(int32) error) error {
	if len(ix.nodes) == 0 {
		return nil
	}
	r := BoundsOf(a, b)
	var buf [64]int32
	stack := append(buf[:0], 0)
	for len(stack) > 0 {
		nd := &ix.nodes[stack[len(stack)-1]]
		stack = stack[:len(stack)-1]
		if err := w.spend(1); err != nil {
			return err
		}
		if !nd.box.Overlaps(r) {
			continue
		}
		p, q := project(a, nd.normal), project(b, nd.normal)
		if max(p, q) < nd.lo-ix.slack || min(p, q) > nd.hi+ix.slack || boxFarFromLine(a, b, nd.box) {
			continue
		}
		if nd.last == 0 {
			stack = append(stack, nd.right, nd.left)
			continue
		}
		for k := nd.first; k < nd.last; k++ {
			it := &ix.items[k]
			if it.id > i && BoundsOf(it.a, it.b).Overlaps(r) {
				if err := f(it.id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
