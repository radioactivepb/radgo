package vectorize

import "math"

type tracer struct {
	bm   []uint8
	w, h int
	sw   float64
	o    Options
}

type chain struct {
	pts    []Point
	closed bool
}

var nbr8 = [8][2]int{{1, 0}, {1, 1}, {0, 1}, {-1, 1}, {-1, 0}, {-1, -1}, {0, -1}, {1, -1}}

func (t *tracer) deg(i int) int {
	n := 0
	for _, d := range nbr8 {
		n += int(t.bm[i+d[1]*t.w+d[0]])
	}
	return n
}

// chains follows the skeleton between nodes (ends and junctions).
func (t *tracer) chains() []chain {
	w := t.w
	deg := make([]uint8, len(t.bm))
	var nodes []int
	for i, v := range t.bm {
		if v == 0 {
			continue
		}
		d := t.deg(i)
		deg[i] = uint8(d)
		if d != 2 {
			nodes = append(nodes, i)
		}
	}
	// Junction clusters: adjacent junction pixels form one node whose
	// position is their mean.
	cluster := make([]int32, len(t.bm))
	var centers []Point
	var stack []int
	for _, i := range nodes {
		if cluster[i] != 0 {
			continue
		}
		id := int32(len(centers) + 1)
		var sx, sy, n float64
		stack = append(stack[:0], i)
		cluster[i] = id
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			sx += float64(p % w)
			sy += float64(p / w)
			n++
			if deg[p] < 3 {
				continue // ends do not merge with neighbours
			}
			for _, d := range nbr8 {
				q := p + d[1]*w + d[0]
				if t.bm[q] != 0 && deg[q] >= 3 && cluster[q] == 0 {
					cluster[q] = id
					stack = append(stack, q)
				}
			}
		}
		centers = append(centers, Point{sx / n, sy / n})
	}
	visited := make([]bool, len(t.bm))
	pt := func(i int) Point { return Point{float64(i % w), float64(i / w)} }
	var out []chain
	walk := func(start, first int) {
		c := chain{pts: []Point{centers[cluster[start]-1]}}
		prev, cur := start, first
		for {
			if cluster[cur] != 0 {
				if cluster[cur] == cluster[start] && len(c.pts) == 1 {
					return // inside the same junction cluster
				}
				c.pts = append(c.pts, centers[cluster[cur]-1])
				break
			}
			if visited[cur] {
				return
			}
			visited[cur] = true
			c.pts = append(c.pts, pt(cur))
			next, best := -1, 0
			for _, d := range nbr8 {
				q := cur + d[1]*w + d[0]
				if q == prev || t.bm[q] == 0 {
					continue
				}
				score := 0
				switch {
				case cluster[q] != 0:
					if cluster[q] == cluster[start] && len(c.pts) <= 2 {
						continue
					}
					score = 3
				case visited[q]:
					continue
				case d[0] == 0 || d[1] == 0:
					score = 2
				default:
					score = 1
				}
				if score > best {
					next, best = q, score
				}
			}
			if next == -1 {
				break
			}
			prev, cur = cur, next
		}
		if len(c.pts) >= 2 {
			out = append(out, c)
		}
	}
	for _, i := range nodes {
		for _, d := range nbr8 {
			q := i + d[1]*w + d[0]
			if t.bm[q] != 0 && !visited[q] && cluster[q] != cluster[i] {
				if cluster[q] != 0 {
					// two nodes touching directly
					if cluster[q] > cluster[i] {
						out = append(out, chain{pts: []Point{centers[cluster[i]-1], centers[cluster[q]-1]}})
					}
					continue
				}
				walk(i, q)
			}
		}
	}
	// Closed loops with no node (circles, rectangles drawn as one loop).
	for i, v := range t.bm {
		if v == 0 || visited[i] || cluster[i] != 0 {
			continue
		}
		c := chain{closed: true}
		prev, cur := -1, i
		for !visited[cur] {
			visited[cur] = true
			c.pts = append(c.pts, pt(cur))
			next := -1
			for _, d := range nbr8 {
				q := cur + d[1]*w + d[0]
				if q != prev && t.bm[q] != 0 && !visited[q] {
					next = q
					if d[0] == 0 || d[1] == 0 {
						break
					}
				}
			}
			if next == -1 {
				break
			}
			prev, cur = cur, next
		}
		if len(c.pts) >= 6 {
			out = append(out, c)
		}
	}
	return out
}

// fit turns one chain into lines and arcs.
func (t *tracer) fit(c chain) []Shape {
	tol := t.o.Tolerance
	pts := c.pts
	if !c.closed && len(pts) >= 6 && dist(pts[0], pts[len(pts)-1]) < 1 {
		// a loop hanging off one junction: a terminal circle
		if cx, cy, r, ok := fitCircle(pts[1:len(pts)-1], tol); ok && r >= 1.5 {
			return []Shape{{Kind: Circle, Center: Point{cx, cy}, Radius: r}}
		}
	}
	if c.closed {
		if cx, cy, r, ok := fitCircle(pts, tol); ok && r >= 1.5 {
			return []Shape{{Kind: Circle, Center: Point{cx, cy}, Radius: r}}
		}
		pts = append(pts, pts[0])
	}
	if len(pts) < 2 {
		return nil
	}
	// One straight line or one arc for the whole run, when it fits.
	// Points within a stroke width of a junction are skipped when
	// fitting: thinning bends the centre line there.
	if !c.closed {
		inner := trimEnds(pts, t.sw)
		if l := lineFit(pts); maxLineDev(inner, l.P0, l.P1) <= tol {
			return []Shape{l}
		}
		if len(inner) >= 6 {
			if s, ok := t.arc(inner); ok {
				// stretch the arc to the chain's real ends
				s = arcThrough(s, pts[0], pts[len(pts)-1])
				return []Shape{s}
			}
		}
	}
	idx := simplify(pts, tol)
	var out []Shape
	k := 0
	for k < len(idx)-1 {
		// Try the longest arc starting at vertex k spanning >= 3 segments.
		best := -1
		var bs Shape
		for j := k + 2; j < len(idx); j++ {
			seg := pts[idx[k] : idx[j]+1]
			s, ok := t.arc(seg)
			if !ok {
				break
			}
			best, bs = j, s
		}
		if best > 0 {
			out = append(out, bs)
			k = best
			continue
		}
		seg := pts[idx[k] : idx[k+1]+1]
		out = append(out, lineFit(seg))
		k++
	}
	// Join consecutive lines at the intersection of their fitted lines.
	for i := 0; i+1 < len(out); i++ {
		a, b := &out[i], &out[i+1]
		if a.Kind != Line || b.Kind != Line {
			continue
		}
		if p, ok := intersect(a.P0, a.P1, b.P0, b.P1); ok && dist(p, a.P1) < 2*tol+t.sw {
			a.P1, b.P0 = p, p
		} else {
			m := Point{(a.P1.X + b.P0.X) / 2, (a.P1.Y + b.P0.Y) / 2}
			a.P1, b.P0 = m, m
		}
	}
	return out
}

func (t *tracer) arc(seg []Point) (Shape, bool) {
	tol := t.o.Tolerance
	if len(seg) < 8 {
		return Shape{}, false
	}
	cx, cy, r, ok := fitCircle(seg, tol)
	if !ok || r < 1.5 {
		return Shape{}, false
	}
	// A huge radius is really a straight line.
	chord := dist(seg[0], seg[len(seg)-1])
	sag := r - math.Sqrt(math.Max(0, r*r-chord*chord/4))
	if sag < 1.5*tol && chord < 2*r {
		return Shape{}, false
	}
	a0 := math.Atan2(seg[0].Y-cy, seg[0].X-cx)
	// accumulate the swept angle along the points
	sweep, prev := 0.0, a0
	for _, p := range seg[1:] {
		a := math.Atan2(p.Y-cy, p.X-cx)
		d := a - prev
		for d > math.Pi {
			d -= 2 * math.Pi
		}
		for d < -math.Pi {
			d += 2 * math.Pi
		}
		sweep += d
		prev = a
	}
	if math.Abs(sweep) < 25*math.Pi/180 || math.Abs(sweep) > 2*math.Pi {
		return Shape{}, false
	}
	s := Shape{Kind: Arc, Center: Point{cx, cy}, Radius: r}
	p0 := Point{cx + r*math.Cos(a0), cy + r*math.Sin(a0)}
	p1 := Point{cx + r*math.Cos(a0+sweep), cy + r*math.Sin(a0+sweep)}
	s.P0, s.P1 = p0, p1
	if sweep > 0 {
		s.Start, s.End = a0, a0+sweep
	} else {
		s.Start, s.End = a0+sweep, a0
	}
	return s, true
}

// fitCircle fits a circle (algebraic fit refined by Gauss-Newton) and
// reports whether every point is within tol of it.
func fitCircle(p []Point, tol float64) (cx, cy, r float64, ok bool) {
	n := float64(len(p))
	if n < 5 {
		return
	}
	var mx, my float64
	for _, q := range p {
		mx += q.X
		my += q.Y
	}
	mx /= n
	my /= n
	var suu, svv, suv, suuu, svvv, suvv, svuu float64
	for _, q := range p {
		u, v := q.X-mx, q.Y-my
		suu += u * u
		svv += v * v
		suv += u * v
		suuu += u * u * u
		svvv += v * v * v
		suvv += u * v * v
		svuu += v * u * u
	}
	det := suu*svv - suv*suv
	if math.Abs(det) < 1e-9 {
		return
	}
	b1 := 0.5 * (suuu + suvv)
	b2 := 0.5 * (svvv + svuu)
	uc := (b1*svv - b2*suv) / det
	vc := (suu*b2 - suv*b1) / det
	cx, cy = uc+mx, vc+my
	r = math.Sqrt(uc*uc + vc*vc + (suu+svv)/n)
	// Gauss-Newton on geometric distance
	for it := 0; it < 10; it++ {
		var J [3][3]float64
		var g [3]float64
		for _, q := range p {
			dx, dy := q.X-cx, q.Y-cy
			d := math.Hypot(dx, dy)
			if d < 1e-9 {
				continue
			}
			res := d - r
			j := [3]float64{-dx / d, -dy / d, -1}
			for a := 0; a < 3; a++ {
				g[a] += j[a] * res
				for b := 0; b < 3; b++ {
					J[a][b] += j[a] * j[b]
				}
			}
		}
		dx, ok2 := solve3(J, g)
		if !ok2 {
			break
		}
		cx -= dx[0]
		cy -= dx[1]
		r -= dx[2]
		if math.Abs(dx[0])+math.Abs(dx[1])+math.Abs(dx[2]) < 1e-4 {
			break
		}
	}
	if r <= 0 || math.IsNaN(r) {
		return 0, 0, 0, false
	}
	for _, q := range p {
		if math.Abs(math.Hypot(q.X-cx, q.Y-cy)-r) > tol {
			return cx, cy, r, false
		}
	}
	return cx, cy, r, true
}

func solve3(A [3][3]float64, b [3]float64) ([3]float64, bool) {
	var x [3]float64
	M := [3][4]float64{{A[0][0], A[0][1], A[0][2], b[0]}, {A[1][0], A[1][1], A[1][2], b[1]}, {A[2][0], A[2][1], A[2][2], b[2]}}
	for c := 0; c < 3; c++ {
		p := c
		for r := c + 1; r < 3; r++ {
			if math.Abs(M[r][c]) > math.Abs(M[p][c]) {
				p = r
			}
		}
		if math.Abs(M[p][c]) < 1e-12 {
			return x, false
		}
		M[c], M[p] = M[p], M[c]
		for r := 0; r < 3; r++ {
			if r != c {
				f := M[r][c] / M[c][c]
				for k := c; k < 4; k++ {
					M[r][k] -= f * M[c][k]
				}
			}
		}
	}
	for i := range x {
		x[i] = M[i][3] / M[i][i]
	}
	return x, true
}

// simplify returns Douglas-Peucker vertex indices (first and last
// included).
func simplify(p []Point, tol float64) []int {
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	type span struct{ a, b int }
	st := []span{{0, len(p) - 1}}
	for len(st) > 0 {
		s := st[len(st)-1]
		st = st[:len(st)-1]
		if s.b-s.a < 2 {
			continue
		}
		bi, bd := -1, tol
		for i := s.a + 1; i < s.b; i++ {
			if d := segDist(p[i], p[s.a], p[s.b]); d > bd {
				bi, bd = i, d
			}
		}
		if bi >= 0 {
			keep[bi] = true
			st = append(st, span{s.a, bi}, span{bi, s.b})
		}
	}
	var idx []int
	for i, k := range keep {
		if k {
			idx = append(idx, i)
		}
	}
	return idx
}

// lineFit fits a line through the points (orthogonal regression) and
// returns the segment between the projections of the first and last.
func lineFit(p []Point) Shape {
	if len(p) <= 2 {
		return Shape{Kind: Line, P0: p[0], P1: p[len(p)-1]}
	}
	var mx, my float64
	for _, q := range p {
		mx += q.X
		my += q.Y
	}
	n := float64(len(p))
	mx /= n
	my /= n
	var cxx, cyy, cxy float64
	// the chain's end points are node centres: weight them lightly
	for _, q := range p {
		dx, dy := q.X-mx, q.Y-my
		cxx += dx * dx
		cyy += dy * dy
		cxy += dx * dy
	}
	th := 0.5 * math.Atan2(2*cxy, cxx-cyy)
	ux, uy := math.Cos(th), math.Sin(th)
	proj := func(q Point) Point {
		t := (q.X-mx)*ux + (q.Y-my)*uy
		return Point{mx + t*ux, my + t*uy}
	}
	return Shape{Kind: Line, P0: proj(p[0]), P1: proj(p[len(p)-1])}
}

func dist(a, b Point) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

// segDist is the distance from p to segment a-b.
func segDist(p, a, b Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return dist(p, a)
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / l2
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(p.X-a.X-t*dx, p.Y-a.Y-t*dy)
}

// lineDist is the distance from p to the infinite line through a and b.
func lineDist(p, a, b Point) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := math.Hypot(dx, dy)
	if l == 0 {
		return dist(p, a)
	}
	return math.Abs((p.X-a.X)*dy-(p.Y-a.Y)*dx) / l
}

// intersect returns the intersection of the infinite lines a0-a1 and
// b0-b1.
func intersect(a0, a1, b0, b1 Point) (Point, bool) {
	d1x, d1y := a1.X-a0.X, a1.Y-a0.Y
	d2x, d2y := b1.X-b0.X, b1.Y-b0.Y
	den := d1x*d2y - d1y*d2x
	l := math.Hypot(d1x, d1y) * math.Hypot(d2x, d2y)
	if l == 0 || math.Abs(den)/l < math.Sin(5*math.Pi/180) {
		return Point{}, false
	}
	t := ((b0.X-a0.X)*d2y - (b0.Y-a0.Y)*d2x) / den
	return Point{a0.X + t*d1x, a0.Y + t*d1y}, true
}

// trimEnds drops the points within d of either end of an open run, but
// keeps at least half of them.
func trimEnds(p []Point, d float64) []Point {
	a, b := 0, len(p)-1
	for a < len(p)/4 && dist(p[a], p[0]) < d {
		a++
	}
	for b > 3*len(p)/4 && dist(p[b], p[len(p)-1]) < d {
		b--
	}
	return p[a : b+1]
}

func maxLineDev(p []Point, a, b Point) float64 {
	m := 0.0
	for _, q := range p {
		m = math.Max(m, lineDist(q, a, b))
	}
	return m
}

// arcThrough extends arc s so it starts and ends at the angles of a
// and b (a is on the Start side of the traversal).
func arcThrough(s Shape, a, b Point) Shape {
	aa := math.Atan2(a.Y-s.Center.Y, a.X-s.Center.X)
	ab := math.Atan2(b.Y-s.Center.Y, b.X-s.Center.X)
	// which end of s is near a?
	if dist(a, s.P1) < dist(a, s.P0) {
		aa, ab = ab, aa
	}
	// s runs Start..End increasing; P0 is at the traversal start, which
	// may be Start or End.
	mid := (s.Start + s.End) / 2
	norm := func(x float64) float64 {
		for x < mid-math.Pi {
			x += 2 * math.Pi
		}
		for x > mid+math.Pi {
			x -= 2 * math.Pi
		}
		return x
	}
	aa, ab = norm(aa), norm(ab)
	lo, hi := math.Min(aa, ab), math.Max(aa, ab)
	if hi-lo < 1e-6 {
		return s
	}
	s.Start, s.End = lo, hi
	r := s.Radius
	pa := Point{s.Center.X + r*math.Cos(aa), s.Center.Y + r*math.Sin(aa)}
	pb := Point{s.Center.X + r*math.Cos(ab), s.Center.Y + r*math.Sin(ab)}
	s.P0, s.P1 = pa, pb
	return s
}
