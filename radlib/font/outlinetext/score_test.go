package outlinetext

import (
	"math"
	"math/rand"
	"slices"
	"sort"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The reference rasteriser and scorer below are the v0.3.1 code, kept to
// check that the faster versions give bit-identical scores.

// fill rasterises closed polygons (each a ring of points). With evenOdd false
// the nonzero winding rule is used. Pixels are OR'ed into the bitmap.
func (b *bitmap) refFill(rings [][]drawing.Point, evenOdd bool) {
	type edge struct {
		x0, y0, x1, y1 float64
		dir            int
	}
	var edges []edge
	for _, r := range rings {
		n := len(r)
		for i := 0; i < n; i++ {
			p, q := r[i], r[(i+1)%n]
			if p.Y == q.Y {
				continue
			}
			d := 1
			if p.Y > q.Y {
				p, q = q, p
				d = -1
			}
			edges = append(edges, edge{p.X, p.Y, q.X, q.Y, d})
		}
	}
	if len(edges) == 0 {
		return
	}
	type cross struct {
		x   float64
		dir int
	}
	var xs []cross
	for j := 0; j < b.h; j++ {
		y := b.y0 + (float64(j)+0.5)*b.px
		xs = xs[:0]
		for _, e := range edges {
			if y < e.y0 || y >= e.y1 {
				continue
			}
			t := (y - e.y0) / (e.y1 - e.y0)
			xs = append(xs, cross{e.x0 + t*(e.x1-e.x0), e.dir})
		}
		if len(xs) < 2 {
			continue
		}
		sort.Slice(xs, func(a, c int) bool { return xs[a].x < xs[c].x })
		wind := 0
		for k := 0; k < len(xs)-1; k++ {
			if evenOdd {
				wind ^= 1
			} else {
				wind += xs[k].dir
			}
			if wind == 0 {
				continue
			}
			// pixels whose centres lie in [xs[k].x, xs[k+1].x)
			i0 := int(math.Ceil((xs[k].x-b.x0)/b.px - 0.5))
			i1 := int(math.Ceil((xs[k+1].x-b.x0)/b.px - 0.5))
			if i0 < 0 {
				i0 = 0
			}
			if i1 > b.w {
				i1 = b.w
			}
			for i := i0; i < i1; i++ {
				b.row(j)[i/64] |= 1 << (i % 64)
			}
		}
	}
}

// pixel is pixel k, counted row by row.
func (b *bitmap) pixel(k int) bool { return b.has(k%b.w, k/b.w) }

func (b *bitmap) pixels() []bool {
	out := make([]bool, b.w*b.h)
	for k := range out {
		out[k] = b.pixel(k)
	}
	return out
}

// refDilate is dilate, pixel by pixel.
func (b *bitmap) refDilate() *bitmap {
	d := *b
	d.blank()
	for j := range b.h {
		for i := range b.w {
			for y := max(j-1, 0); y <= min(j+1, b.h-1); y++ {
				for x := max(i-1, 0); x <= min(i+1, b.w-1); x++ {
					if b.has(x, y) {
						d.row(j)[i/64] |= 1 << (i % 64)
					}
				}
			}
		}
	}
	return &d
}

// refErode is erode, pixel by pixel.
func (b *bitmap) refErode() *bitmap {
	d := *b
	d.blank()
	for j := 1; j < b.h-1; j++ {
		for i := 1; i < b.w-1; i++ {
			all := true
			for y := j - 1; y <= j+1; y++ {
				for x := i - 1; x <= i+1; x++ {
					all = all && b.has(x, y)
				}
			}
			if all {
				d.row(j)[i/64] |= 1 << (i % 64)
			}
		}
	}
	return &d
}

// refCounters is counters by flooding every patch of paper.
func (b *bitmap) refCounters(minArea int) []pixBox {
	seen := b.pixels()
	var out []pixBox
	for k0 := range seen {
		if seen[k0] {
			continue
		}
		seen[k0] = true
		area, open, box := 0, false, pixBox{b.w, b.h, -1, -1}
		for stack := []int{k0}; len(stack) > 0; {
			k := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			area++
			i, j := k%b.w, k/b.w
			box = pixBox{min(box.i0, i), min(box.j0, j), max(box.i1, i), max(box.j1, j)}
			open = open || i == 0 || j == 0 || i == b.w-1 || j == b.h-1
			for _, q := range [4][2]int{{i - 1, j}, {i + 1, j}, {i, j - 1}, {i, j + 1}} {
				if m := q[1]*b.w + q[0]; q[0] >= 0 && q[1] >= 0 && q[0] < b.w && q[1] < b.h && !seen[m] {
					seen[m] = true
					stack = append(stack, m)
				}
			}
		}
		if !open && area >= minArea {
			out = append(out, box)
		}
	}
	return out
}

// Whole words at once do what pixel by pixel does, whatever the width.
func TestBitmapMatchesReference(t *testing.T) {
	rnd := rand.New(rand.NewSource(5))
	for iter := range 600 {
		b := &bitmap{w: 1 + rnd.Intn(140), h: 1 + rnd.Intn(40), px: 1}
		b.blank()
		ref := make([]bool, b.w*b.h)
		for range rnd.Intn(1 + b.w*b.h/4) {
			i, j := rnd.Intn(b.w), rnd.Intn(b.h)
			n := min(b.w-i, 1+rnd.Intn(1+rnd.Intn(80)))
			setSpan(b.row(j), i, i+n)
			for x := range n {
				ref[j*b.w+i+x] = true
			}
		}
		if !slices.Equal(b.pixels(), ref) {
			t.Fatalf("iter %d: spans differ", iter)
		}
		n := 0
		for _, v := range ref {
			if v {
				n++
			}
		}
		if b.count() != n {
			t.Fatalf("iter %d: %d pixels, want %d", iter, b.count(), n)
		}
		if !slices.Equal(b.dilate().bits, b.refDilate().bits) {
			t.Fatalf("iter %d: dilate differs", iter)
		}
		if !slices.Equal(b.erode().bits, b.refErode().bits) {
			t.Fatalf("iter %d: erode differs", iter)
		}
		if got, want := b.counters(2), b.refCounters(2); !slices.Equal(got, want) {
			t.Fatalf("iter %d: counters %v, want %v", iter, got, want)
		}
	}
}

func (s *scorer) refScoreAt(ps []placed) float64 {
	em := s.em
	b := *s.win
	b.blank()
	var rings [][]drawing.Point
	for _, pl := range ps {
		for _, rg := range pl.t.rings {
			q := make([]drawing.Point, len(rg))
			for k, p := range rg {
				q[k] = drawing.Point{X: pl.ox + p.X*em, Y: s.base + p.Y*em}
			}
			rings = append(rings, q)
		}
	}
	b.refFill(rings, false)
	db := b.refDilate()
	nb, mb, ma, in, un := 0, 0, 0, 0, 0
	for i, v := range b.pixels() {
		a := s.win.pixel(i)
		if v {
			nb++
			if s.dil.pixel(i) {
				mb++
			}
		}
		if a && db.pixel(i) {
			ma++
		}
		if a && v {
			in++
		}
		if a || v {
			un++
		}
	}
	if nb == 0 || s.n == 0 || un == 0 {
		return 0
	}
	ra, rb := float64(ma)/float64(s.n), float64(mb)/float64(nb)
	return 0.5*(ra*rb) + 0.5*float64(in)/float64(un)
}

func TestScoreAtMatchesReference(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	f := rz.faces[0]
	rnd := rand.New(rand.NewSource(7))
	for iter := 0; iter < 300; iter++ {
		// a cluster: one glyph, a random polygon, or a pair, jittered
		em := 2 + rnd.Float64()*10
		var rings [][]drawing.Point
		switch iter % 3 {
		case 0, 2:
			for n := 0; n <= iter%3/2; n++ {
				g := f.glyphs[rnd.Intn(len(f.glyphs))]
				dx := float64(n) * 0.7 * em
				for _, rg := range g.rings {
					q := make([]drawing.Point, len(rg))
					for k, p := range rg {
						q[k] = drawing.Point{X: dx + p.X*em + rnd.Float64()*0.02*em, Y: p.Y*em + rnd.Float64()*0.02*em}
					}
					rings = append(rings, q)
				}
			}
		case 1:
			k := 3 + rnd.Intn(7)
			var q []drawing.Point
			for j := 0; j < k; j++ {
				a := 2 * math.Pi * float64(j) / float64(k)
				r := em * (0.2 + 0.5*rnd.Float64())
				q = append(q, drawing.Point{X: em/2 + r*math.Cos(a), Y: em/2 + r*math.Sin(a)})
			}
			rings = append(rings, q)
		}
		c := &framed{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1), rings: rings}
		for _, rg := range rings {
			for _, p := range rg {
				c.x0, c.y0 = math.Min(c.x0, p.X), math.Min(c.y0, p.Y)
				c.x1, c.y1 = math.Max(c.x1, p.X), math.Max(c.y1, p.Y)
			}
		}
		sc := newScorer(c, em, rnd.Float64()*0.1*em)
		for k := 0; k < 40; k++ {
			ps := []placed{{f.glyphs[rnd.Intn(len(f.glyphs))], c.x0 + (rnd.Float64()-0.6)*em}}
			if k%2 == 1 {
				ps = append(ps, placed{f.glyphs[rnd.Intn(len(f.glyphs))], ps[0].ox + (0.3+rnd.Float64())*em})
			}
			if k%4 == 3 { // drawn the other way round: where both are, their windings cancel
				back := *ps[1].t
				back.rings = slices.Clone(back.rings)
				for i, r := range back.rings {
					back.rings[i] = slices.Clone(r)
					slices.Reverse(back.rings[i])
				}
				ps[1].t = &back
			}
			got, want := sc.scoreAt(ps), sc.refScoreAt(ps)
			if got != want {
				t.Fatalf("iter %d/%d: scoreAt = %v, reference %v", iter, k, got, want)
			}
		}
	}
}

func refTolerantScore(a, b *bitmap) float64 {
	da, db := a.refDilate(), b.refDilate()
	na, nb, ma, mb, in, un := 0, 0, 0, 0, 0, 0
	for i, v := range a.pixels() {
		w := b.pixel(i)
		if v {
			na++
			if db.pixel(i) {
				ma++
			}
		}
		if w {
			nb++
			if da.pixel(i) {
				mb++
			}
		}
		if v && w {
			in++
		}
		if v || w {
			un++
		}
	}
	if na == 0 || nb == 0 {
		return 0
	}
	ov := 0.0
	if un > 0 {
		ov = float64(in) / float64(un)
	}
	ra, rb := float64(ma)/float64(na), float64(mb)/float64(nb)
	return 0.5*(ra*rb) + 0.5*ov
}

func TestFillMatchesReference(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	for iter := 0; iter < 500; iter++ {
		var rings [][]drawing.Point
		for r := 0; r < 1+rnd.Intn(3); r++ {
			var q []drawing.Point
			for j := 0; j < 3+rnd.Intn(8); j++ {
				q = append(q, drawing.Point{X: rnd.Float64()*30 - 5, Y: rnd.Float64()*30 - 5})
			}
			rings = append(rings, q)
		}
		for _, eo := range []bool{false, true} {
			a := newBitmap(0, 0, 20, 20, 0.5)
			b := newBitmap(0, 0, 20, 20, 0.5)
			a.fill(rings, eo)
			b.refFill(rings, eo)
			for i := range a.w * a.h {
				if a.pixel(i) != b.pixel(i) {
					t.Fatalf("iter %d evenOdd %v: pixel %d differs", iter, eo, i)
				}
			}
			// shift one copy to compare two different shapes
			c := newBitmap(0, 0, 20, 20, 0.5)
			c.fill(rings[:1], eo)
			if got, want := tolerantScore(a, c), refTolerantScore(a, c); got != want {
				t.Fatalf("iter %d: tolerantScore = %v, reference %v", iter, got, want)
			}
		}
	}
}

func BenchmarkSplitPair(b *testing.B) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		b.Fatal(err)
	}
	f := rz.faces[0]
	// a blob no glyph pair explains, the worst case for splitPair
	em := 5.0
	q := []drawing.Point{{X: 0, Y: 0}, {X: 0.9 * em, Y: 0.1 * em}, {X: 0.5 * em, Y: 0.7 * em}}
	c := &framed{x0: 0, y0: 0, x1: 0.9 * em, y1: 0.7 * em, rings: [][]drawing.Point{q}}
	sc := newScorer(c, em, 0)
	r := &rec{opt: Options{MaxPairSolidity: 1}} // a convex blob: keep the pair search
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.splitPair(sc, f, false, nil)
	}
}

// refPlace is the v0.3.1 place.
func refPlace(c *framed, t *template, em, x, base float64) float64 {
	ox := x - t.minX*em
	tx0, ty0 := ox+t.minX*em, base+t.minY*em
	tx1, ty1 := ox+t.maxX*em, base+t.maxY*em
	px := em / 28
	b0 := newBitmap(math.Min(c.x0, tx0)-px, math.Min(c.y0, ty0)-px, math.Max(c.x1, tx1)+px, math.Max(c.y1, ty1)+px, px)
	b1 := *b0
	b1.blank()
	b0.refFill(c.rings, true)
	rings := make([][]drawing.Point, len(t.rings))
	for i, rg := range t.rings {
		q := make([]drawing.Point, len(rg))
		for k, p := range rg {
			q[k] = drawing.Point{X: ox + p.X*em, Y: base + p.Y*em}
		}
		rings[i] = q
	}
	b1.refFill(rings, false)
	return refTolerantScore(b0, &b1)
}

func TestPlaceMatchesReference(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	f := rz.faces[0]
	rnd := rand.New(rand.NewSource(11))
	for iter := 0; iter < 60; iter++ {
		em := 2 + rnd.Float64()*10
		g := f.glyphs[rnd.Intn(len(f.glyphs))]
		var rings [][]drawing.Point
		for _, rg := range g.rings {
			q := make([]drawing.Point, len(rg))
			for k, p := range rg {
				q[k] = drawing.Point{X: 3 + p.X*em + rnd.Float64()*0.03*em, Y: 1 + p.Y*em + rnd.Float64()*0.03*em}
			}
			rings = append(rings, q)
		}
		c := &framed{x0: math.Inf(1), y0: math.Inf(1), x1: math.Inf(-1), y1: math.Inf(-1), rings: rings}
		for _, rg := range rings {
			for _, p := range rg {
				c.x0, c.y0 = math.Min(c.x0, p.X), math.Min(c.y0, p.Y)
				c.x1, c.y1 = math.Max(c.x1, p.X), math.Max(c.y1, p.Y)
			}
		}
		// the pass-1 loop: every template, sized to the cluster, one cache
		pc := &placeCache{c: c}
		for _, tp := range f.glyphs {
			if tp.h() < 0.3 {
				continue
			}
			e := c.h() / tp.h()
			base := c.y0 - tp.minY*e
			got := placeAbove(c, tp, e, c.x0, base, math.Inf(-1), false, pc)
			if want := refPlace(c, tp, e, c.x0, base); got != want {
				t.Fatalf("iter %d %q: place = %v, reference %v", iter, tp.r, got, want)
			}
		}
	}
}
