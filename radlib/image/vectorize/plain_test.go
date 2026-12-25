package vectorize

import (
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"testing"
)

// The plain versions of what cleanup.go and vectorize.go do with an index:
// every pair, and every pixel.

func plainMergeCollinear(lines []Shape, sw, tol float64, budget *int64) []Shape {
	type item struct {
		dir    float64 // angle in [0, π)
		off    float64 // signed distance of the line from the origin
		t0, t1 float64 // extent along the direction
		w      float64 // weight (length)
		dead   bool
	}
	items := make([]item, len(lines))
	for i, l := range lines {
		dx, dy := l.P1.X-l.P0.X, l.P1.Y-l.P0.Y
		a := math.Atan2(dy, dx)
		if a < 0 {
			a += math.Pi
		}
		if a >= math.Pi {
			a -= math.Pi
		}
		ux, uy := math.Cos(a), math.Sin(a)
		t0 := l.P0.X*ux + l.P0.Y*uy
		t1 := l.P1.X*ux + l.P1.Y*uy
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		items[i] = item{dir: a, off: -l.P0.X*uy + l.P0.Y*ux, t0: t0, t1: t1, w: t1 - t0}
	}
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return items[order[a]].t0 < items[order[b]].t0 })
	gap := 2 * sw
	angTol := 1.5 * math.Pi / 180
	for changed := true; changed && *budget > 0; {
		changed = false
		for ai, i := range order {
			a := &items[i]
			if a.dead {
				continue
			}
			ux, uy := math.Cos(a.dir), math.Sin(a.dir)
			for _, j := range order[ai+1:] {
				if *budget <= 0 {
					break
				}
				*budget--
				b := &items[j]
				if b.dead {
					continue
				}
				da := math.Abs(a.dir - b.dir)
				da = math.Min(da, math.Pi-da)
				if da > angTol {
					continue
				}
				// express b in a's frame
				lb := lines[j]
				ob0 := -lb.P0.X*uy + lb.P0.Y*ux
				ob1 := -lb.P1.X*uy + lb.P1.Y*ux
				if math.Abs(ob0-a.off) > tol+0.5 || math.Abs(ob1-a.off) > tol+0.5 {
					continue
				}
				s0 := lb.P0.X*ux + lb.P0.Y*uy
				s1 := lb.P1.X*ux + lb.P1.Y*uy
				if s0 > s1 {
					s0, s1 = s1, s0
				}
				if s0 > a.t1+gap || s1 < a.t0-gap {
					continue
				}
				// merge b into a
				wa, wb := a.w, s1-s0
				off := (a.off*wa + (ob0+ob1)/2*wb) / math.Max(wa+wb, 1e-9)
				a.t0, a.t1 = math.Min(a.t0, s0), math.Max(a.t1, s1)
				a.off = off
				a.w = wa + wb
				b.dead = true
				// rebuild line a
				lines[i] = Shape{Kind: Line,
					P0: Point{a.t0*ux - off*uy, a.t0*uy + off*ux},
					P1: Point{a.t1*ux - off*uy, a.t1*uy + off*ux}}
				changed = true
			}
		}
	}
	var out []Shape
	for i, it := range items {
		if !it.dead {
			out = append(out, lines[i])
		}
	}
	return out
}

func plainCloseJoints(lines []Shape, sw, reach float64) []Shape {
	stub := math.Max(sw, 2.5)
	for i := range lines {
		for end := 0; end < 2; end++ {
			l := &lines[i]
			e, far := l.P0, l.P1
			if end == 1 {
				e, far = far, e
			}
			best, bestD := Point{}, math.Inf(1)
			for j := range lines {
				if j == i {
					continue
				}
				m := lines[j]
				if segDist(e, m.P0, m.P1) > reach+0.5 {
					continue
				}
				p, ok := intersect(l.P0, l.P1, m.P0, m.P1)
				if !ok {
					continue
				}
				d := dist(p, e)
				// the intersection must be near the end, and on m or
				// just past its end
				if d > reach || segDist(p, m.P0, m.P1) > reach {
					continue
				}
				if dist(p, far) < d && dist(e, far) > stub {
					continue
				}
				if d < bestD {
					best, bestD = p, d
				}
			}
			if bestD < math.Inf(1) {
				if end == 0 {
					l.P0 = best
				} else {
					l.P1 = best
				}
			}
		}
	}
	return lines
}

func plainFindRings(bm []uint8, w, h int, sw float64) []Shape {
	seen := make([]bool, len(bm))
	var rings []Shape
	var stack []int
	maxArea := w * h / 4
	for i, v := range bm {
		if v != 0 || seen[i] {
			continue
		}
		stack = append(stack[:0], i)
		seen[i] = true
		var sx, sy, n float64
		border := false
		minX, minY, maxX, maxY := w, h, 0, 0
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := p%w, p/w
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				border = true
				continue
			}
			sx += float64(x)
			sy += float64(y)
			n++
			minX, minY, maxX, maxY = min(minX, x), min(minY, y), max(maxX, x), max(maxY, y)
			for _, q := range [4]int{p - 1, p + 1, p - w, p + w} {
				if !seen[q] && bm[q] == 0 {
					seen[q] = true
					stack = append(stack, q)
				}
			}
		}
		if border || n < 3 || int(n) > maxArea {
			continue
		}
		bw, bh := float64(maxX-minX+1), float64(maxY-minY+1)
		if bw > 1.3*bh || bh > 1.3*bw {
			continue
		}
		r := (bw + bh) / 4
		fill := n / (math.Pi * r * r)
		if fill < 0.7 || fill > 1.15 {
			continue
		}
		cx, cy := sx/n, sy/n
		R := r + sw/2 - 0.5
		// the rim must be ink all round, and paper just outside it
		inked, outside := 0, 0
		const K = 48
		for k := 0; k < K; k++ {
			a := 2 * math.Pi * float64(k) / K
			x := int(math.Round(cx + R*math.Cos(a)))
			y := int(math.Round(cy + R*math.Sin(a)))
			if x >= 0 && y >= 0 && x < w && y < h && bm[y*w+x] != 0 {
				inked++
			}
			Ro := R + sw/2 + 1.5
			x = int(math.Round(cx + Ro*math.Cos(a)))
			y = int(math.Round(cy + Ro*math.Sin(a)))
			if x < 0 || y < 0 || x >= w || y >= h || bm[y*w+x] == 0 {
				outside++
			}
		}
		// Lines leave the circle, so allow a quarter of the outside ring
		// to be ink.
		if inked < K*9/10 || outside < K*3/5 {
			continue
		}
		rings = append(rings, Shape{Kind: Circle, Center: Point{cx, cy}, Radius: R})
	}
	return rings
}

func randomLines(r *rand.Rand, n int) []Shape {
	side := 10 + 400*r.Float64()
	var out []Shape
	for range n {
		p := Point{side * r.Float64(), side * r.Float64()}
		if r.IntN(2) == 0 {
			p = Point{math.Round(p.X), math.Round(p.Y)}
		}
		l, a := side/3*r.Float64(), 2*math.Pi*r.Float64()
		switch r.IntN(4) {
		case 0:
			a = math.Pi / 2 * float64(r.IntN(4))
		case 1:
			a = math.Pi/2*float64(r.IntN(4)) + 0.05*(r.Float64()-0.5)
		}
		if r.IntN(20) == 0 {
			l = 0
		}
		q := Point{p.X + l*math.Cos(a), p.Y + l*math.Sin(a)}
		if len(out) > 0 && r.IntN(3) == 0 { // goes on from another
			b := out[r.IntN(len(out))]
			t := 1 + 0.3*r.Float64()
			p, q = b.P1, Point{b.P0.X + (1+t)*(b.P1.X-b.P0.X), b.P0.Y + (1+t)*(b.P1.Y-b.P0.Y)}
		}
		out = append(out, Shape{Kind: Line, P0: p, P1: q})
	}
	return out
}

// Joining goes the same way as with every pair of lines looked at, and stops
// at the same place when the budget is spent.
func TestCleanupIsPlain(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	merged, short := 0, 0
	for k := range 1500 {
		n := r.IntN(60)
		if k%50 == 0 {
			n = 600
		}
		lines := randomLines(r, n)
		sw := 1 + 5*r.Float64()
		tol := math.Max(1, sw/3)
		budget := int64(4 * n * n)
		if k%3 == 0 {
			budget = int64(r.IntN(n*n + 1))
		}
		b0, b1 := budget, budget
		want := plainMergeCollinear(slices.Clone(lines), sw, tol, &b0)
		got := mergeCollinear(slices.Clone(lines), sw, tol, &b1)
		if !slices.Equal(got, want) || b0 != b1 {
			t.Fatalf("%d: %d lines, budget %d: mergeCollinear differs (left %d, want %d)", k, n, budget, b1, b0)
		}
		if len(got) < n {
			merged++
		}
		if b0 == 0 {
			short++
		}
		reach := 1.5*sw + tol
		if want, got = plainCloseJoints(slices.Clone(lines), sw, reach), closeJoints(slices.Clone(lines), sw, reach); !slices.Equal(got, want) {
			t.Fatalf("%d: %d lines: closeJoints differs", k, n)
		}
	}
	if merged < 500 || short < 100 {
		t.Errorf("too little to see: %d merged, %d with the budget spent", merged, short)
	}
}

// Rings are found the same way as by flooding the paper pixel by pixel.
func TestFindRingsIsPlain(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	found := 0
	for k := range 600 {
		w, h := 3+r.IntN(120), 3+r.IntN(120)
		bm := make([]uint8, w*h)
		for range r.IntN(12) {
			cx, cy, rad, sw := float64(r.IntN(w)), float64(r.IntN(h)), 1+20*r.Float64(), 1+3*r.Float64()
			box := r.IntN(3) == 0
			for i := range bm {
				d := math.Hypot(float64(i%w)-cx, float64(i/w)-cy)
				if box {
					d = max(math.Abs(float64(i%w)-cx), math.Abs(float64(i/w)-cy))
				}
				if math.Abs(d-rad) <= sw/2 {
					bm[i] = 1
				}
			}
		}
		if k%4 == 0 {
			for i := range bm {
				if r.IntN(10) == 0 {
					bm[i] ^= 1
				}
			}
		}
		want, got := plainFindRings(bm, w, h, 2), findRings(bm, w, h, 2)
		if !slices.Equal(got, want) {
			t.Fatalf("%d: %dx%d: got %v, want %v", k, w, h, got, want)
		}
		found += len(got)
	}
	if found < 100 {
		t.Errorf("only %d rings", found)
	}
}
