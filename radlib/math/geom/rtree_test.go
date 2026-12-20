package geom

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

type geomTreeItem struct {
	box Rect
	id  int
}

func geomRandBox(r *rand.Rand) Rect {
	p := Pt(r.Float64()*1000, r.Float64()*1000)
	switch r.IntN(5) {
	case 0:
		return Rect{p, p} // a point
	case 1:
		return RectXYWH(p.X, p.Y, r.Float64()*300, 0) // flat
	}
	return RectXYWH(p.X, p.Y, r.ExpFloat64()*10, r.ExpFloat64()*10)
}

// geomCheckTree verifies the R-tree invariants: equal leaf depth, node
// sizes, and parent boxes equal to the union of their children.
func geomCheckTree[T any](t *testing.T, tr *RTree[T]) {
	t.Helper()
	if tr.root == nil {
		if tr.size != 0 {
			t.Fatalf("nil root with size %d", tr.size)
		}
		return
	}
	depth := -1
	count := 0
	var walk func(n *rnode[T], d int, isRoot bool)
	walk = func(n *rnode[T], d int, isRoot bool) {
		if len(n.entries) > rtreeMax || len(n.entries) == 0 {
			t.Fatalf("node with %d entries", len(n.entries))
		}
		if n.leaf {
			if depth >= 0 && depth != d {
				t.Fatalf("leaves at depths %d and %d", depth, d)
			}
			depth = d
			count += len(n.entries)
			return
		}
		for _, e := range n.entries {
			if e.box != e.child.bounds() {
				t.Fatalf("stale box %v, children %v", e.box, e.child.bounds())
			}
			walk(e.child, d+1, false)
		}
	}
	walk(tr.root, 0, true)
	if count != tr.size {
		t.Fatalf("counted %d entries, size %d", count, tr.size)
	}
}

func geomSortedIDs(seq func(func(Rect, int) bool)) []int {
	var ids []int
	for _, id := range seq {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func TestRTreeRandomOps(t *testing.T) {
	r := rand.New(rand.NewPCG(31, 32))
	for round := range 3 {
		var tr RTree[int]
		var model []geomTreeItem
		next := 0
		if round == 2 {
			// Start from a bulk load.
			var es []RTreeEntry[int]
			for range 3000 {
				b := geomRandBox(r)
				es = append(es, RTreeEntry[int]{b, next})
				model = append(model, geomTreeItem{b, next})
				next++
			}
			tr = *NewRTree(es)
		}
		for op := range geomN(20000) {
			switch k := r.IntN(10); {
			case k < 5 || len(model) == 0:
				b := geomRandBox(r)
				if !tr.Insert(b, next) {
					t.Fatal("Insert refused a valid box")
				}
				model = append(model, geomTreeItem{b, next})
				next++
			case k < 8:
				i := r.IntN(len(model))
				it := model[i]
				if !tr.Delete(it.box, func(v int) bool { return v == it.id }) {
					t.Fatalf("Delete of %v failed", it)
				}
				model = slices.Delete(model, i, i+1)
			default:
				q := geomRandBox(r).Inset(-r.Float64() * 50)
				var want []int
				for _, it := range model {
					if it.box.Overlaps(q) {
						want = append(want, it.id)
					}
				}
				slices.Sort(want)
				if got := geomSortedIDs(tr.Search(q)); !slices.Equal(got, want) {
					t.Fatalf("op %d: Search %v: got %d ids, want %d", op, q, len(got), len(want))
				}
			}
			if op%997 == 0 {
				geomCheckTree(t, &tr)
			}
		}
		geomCheckTree(t, &tr)
		if tr.Len() != len(model) {
			t.Fatalf("Len %d, model %d", tr.Len(), len(model))
		}
		if got := len(geomSortedIDs(tr.All())); got != len(model) {
			t.Fatalf("All yielded %d", got)
		}
		want := EmptyRect
		for _, it := range model {
			want = want.Union(it.box)
		}
		if tr.Bounds() != want {
			t.Fatalf("Bounds %v, want %v", tr.Bounds(), want)
		}
		// Delete everything.
		for _, it := range model {
			if !tr.Delete(it.box, func(v int) bool { return v == it.id }) {
				t.Fatal("final Delete failed")
			}
		}
		if tr.Len() != 0 || tr.root != nil || !tr.Bounds().IsEmpty() {
			t.Fatal("tree not empty after deleting all")
		}
	}
}

func TestRTreeNearest(t *testing.T) {
	r := rand.New(rand.NewPCG(33, 34))
	var es []RTreeEntry[int]
	for i := range 2000 {
		es = append(es, RTreeEntry[int]{geomRandBox(r), i})
	}
	tr := NewRTree(es)
	geomCheckTree(t, tr)
	for range geomN(200) {
		p := Pt(r.Float64()*1100-50, r.Float64()*1100-50)
		prev := -1.0
		n := 0
		seen := map[int]bool{}
		for b, id := range tr.Nearest(p) {
			d := b.dist(p)
			if d < prev {
				t.Fatalf("Nearest out of order: %v after %v", d, prev)
			}
			prev = d
			seen[id] = true
			n++
		}
		if n != len(es) || len(seen) != len(es) {
			t.Fatalf("Nearest yielded %d of %d", n, len(es))
		}
		// Early stop: the first one is a true nearest.
		best := math.Inf(1)
		for _, e := range es {
			best = math.Min(best, e.Box.dist(p))
		}
		for b := range tr.Nearest(p) {
			if b.dist(p) != best {
				t.Fatalf("first nearest at %v, best %v", b.dist(p), best)
			}
			break
		}
	}
}

func TestRTreeEdgeCases(t *testing.T) {
	var tr RTree[string]
	for _, b := range []Rect{EmptyRect, {Pt(0, 0), Pt(math.Inf(1), 1)}, {Pt(math.NaN(), 0), Pt(1, 1)}, {Pt(2, 2), Pt(1, 1)}} {
		if tr.Insert(b, "x") {
			t.Errorf("Insert(%v) accepted", b)
		}
	}
	for range tr.Search(Rect{Pt(-1, -1), Pt(1, 1)}) {
		t.Fatal("empty tree yielded")
	}
	for range tr.Nearest(Pt(0, 0)) {
		t.Fatal("empty tree yielded")
	}
	if tr.Delete(Rect{}, nil) {
		t.Fatal("Delete on empty tree")
	}
	tr.Insert(Rect{Pt(1, 1), Pt(1, 1)}, "a")
	tr.Insert(Rect{Pt(1, 1), Pt(1, 1)}, "b")
	// Point query touching a degenerate box.
	var got []string
	for _, v := range tr.Search(Rect{Pt(1, 1), Pt(1, 1)}) {
		got = append(got, v)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("point search %v", got)
	}
	// Early break.
	for range tr.Search(Rect{Pt(0, 0), Pt(2, 2)}) {
		break
	}
	if !tr.Delete(Rect{Pt(1, 1), Pt(1, 1)}, nil) || tr.Len() != 1 {
		t.Error("Delete with nil match")
	}
	if tr.Delete(Rect{Pt(1, 1), Pt(1, 2)}, nil) {
		t.Error("Delete with a different box")
	}
	for range tr.Nearest(Pt(math.NaN(), 0)) {
		t.Error("NaN Nearest yielded")
	}
	if NewRTree[int](nil).Len() != 0 {
		t.Error("empty bulk load")
	}
}

func FuzzRTree(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Fuzz(func(t *testing.T, data []byte) {
		var tr RTree[int]
		var model []geomTreeItem
		for i := 0; i+4 < len(data) && i < 4000; i += 5 {
			b := Rect{Pt(float64(data[i+1]), float64(data[i+2])), Pt(float64(data[i+1])+float64(data[i+3]%8), float64(data[i+2])+float64(data[i+4]%8))}
			switch data[i] % 3 {
			case 0, 1:
				tr.Insert(b, i)
				model = append(model, geomTreeItem{b, i})
			default:
				if len(model) > 0 {
					k := int(data[i+1]) % len(model)
					it := model[k]
					if !tr.Delete(it.box, func(v int) bool { return v == it.id }) {
						t.Fatal("Delete failed")
					}
					model = slices.Delete(model, k, k+1)
				}
			}
		}
		geomCheckTree(t, &tr)
		q := Rect{Pt(64, 64), Pt(160, 160)}
		var want []int
		for _, it := range model {
			if it.box.Overlaps(q) {
				want = append(want, it.id)
			}
		}
		slices.Sort(want)
		if got := geomSortedIDs(tr.Search(q)); !slices.Equal(got, want) {
			t.Fatalf("Search got %v want %v", got, want)
		}
	})
}

func BenchmarkRTreeSearch(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 1))
	var es []RTreeEntry[int]
	for i := range 100000 {
		es = append(es, RTreeEntry[int]{geomRandBox(r), i})
	}
	tr := NewRTree(es)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		p := Pt(float64(i%1000), float64(i*7%1000))
		for range tr.Search(Rect{p, p}.Inset(-2)) {
		}
	}
}

// TestRTreeHeightAfterMassDelete checks that the tree gets shorter as
// it empties: the root is replaced by its only child, so a tree of n
// entries is never taller than one whose non-root nodes hold rtreeMin
// entries each (at least 2·rtreeMin^(h−1) entries at height h ≥ 2).
func TestRTreeHeightAfterMassDelete(t *testing.T) {
	r := rand.New(rand.NewPCG(41, 42))
	height := func(tr *RTree[int]) int {
		h := 0
		for n := tr.root; n != nil; h++ {
			if n.leaf {
				return h + 1
			}
			n = n.entries[0].child
		}
		return h
	}
	maxHeight := func(n int) int {
		h := 1
		for need := 2 * rtreeMin; need <= n; need *= rtreeMin {
			h++
		}
		return h
	}
	for _, bulk := range []bool{false, true} {
		var es []RTreeEntry[int]
		for i := range 5000 {
			es = append(es, RTreeEntry[int]{geomRandBox(r), i})
		}
		var tr *RTree[int]
		if bulk {
			tr = NewRTree(es)
		} else {
			tr = new(RTree[int])
			for _, e := range es {
				tr.Insert(e.Box, e.Value)
			}
		}
		if h := height(tr); h < 4 {
			t.Fatalf("bulk %v: height %d with 5000 entries", bulk, h)
		}
		r.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
		for i, e := range es {
			left := len(es) - i
			if left%500 == 0 || left < 20 {
				geomCheckTree(t, tr)
			}
			if !tr.root.leaf && len(tr.root.entries) < 2 {
				t.Fatalf("bulk %v: inner root with %d entries", bulk, len(tr.root.entries))
			}
			if h := height(tr); h > maxHeight(left) {
				t.Fatalf("bulk %v: height %d with %d entries, want at most %d", bulk, h, left, maxHeight(left))
			}
			if !tr.Delete(e.Box, func(v int) bool { return v == e.Value }) {
				t.Fatal("Delete failed")
			}
		}
		if tr.root != nil {
			t.Fatal("root left after deleting all")
		}
	}
}

// insertAndCount inserts box n times and checks that Len and All agree
// on n and that Search over the box finds every entry (#550).
func insertAndCount(t *testing.T, boxes []Rect) {
	t.Helper()
	var tr RTree[int]
	for i, b := range boxes {
		if !tr.Insert(b, i) {
			t.Fatalf("Insert(%v) refused", b)
		}
	}
	n := 0
	for range tr.All() {
		n++
	}
	if n != len(boxes) || tr.Len() != len(boxes) {
		t.Errorf("inserted %d, Len %d, All yields %d", len(boxes), tr.Len(), n)
	}
	for i, b := range boxes {
		found := false
		for _, v := range tr.Search(b) {
			if v == i {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("entry %d (%v) not found by Search", i, b)
			return
		}
	}
}

func repeatBox(b Rect, n int) []Rect {
	out := make([]Rect, n)
	for i := range out {
		out[i] = b
	}
	return out
}

// TestRTreeAreaOverflow: boxes whose area is +Inf must not be lost in a
// split (#550).
func TestRTreeAreaOverflow(t *testing.T) {
	insertAndCount(t, repeatBox(Rect{Point{-1e200, -1e200}, Point{1e200, 1e200}}, 40))
}

// TestRTreeFlatWide: a flat box wider than MaxFloat64 made Dx +Inf and
// the split panic (#550).
func TestRTreeFlatWide(t *testing.T) {
	insertAndCount(t, repeatBox(Rect{Point{-1e308, 5}, Point{1e308, 5}}, 40))
}

// TestRTreeExtremeRandom mixes ordinary boxes with boxes at the limits of
// float64 and checks that nothing is lost (#550).
func TestRTreeExtremeRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(550, 1))
	coord := func() float64 {
		switch r.IntN(4) {
		case 0:
			return (r.Float64()*2 - 1) * math.MaxFloat64
		case 1:
			return (r.Float64()*2 - 1) * 1e200
		default:
			return (r.Float64()*2 - 1) * 100
		}
	}
	for round := 0; round < 20; round++ {
		boxes := make([]Rect, 300)
		for i := range boxes {
			x0, x1, y0, y1 := coord(), coord(), coord(), coord()
			if r.IntN(5) == 0 {
				y1 = y0 // flat
			}
			boxes[i] = Rect{Point{min(x0, x1), min(y0, y1)}, Point{max(x0, x1), max(y0, y1)}}
		}
		insertAndCount(t, boxes)
	}
}
