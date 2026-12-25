package gfx

import "math"

// Join is how two stroked segments meet.
type Join uint8

const (
	MiterJoin Join = iota // sharp corner, beveled past MiterLimit
	RoundJoin             // circular arc around the corner
	BevelJoin             // corner cut off straight
)

// Cap is how an open stroke ends.
type Cap uint8

const (
	ButtCap   Cap = iota // ends flush with the endpoint
	RoundCap             // semicircle
	SquareCap            // extends half the width past the endpoint
)

// StrokeStyle describes a stroke. The zero value is a 1-pixel-wide stroke
// with miter joins and butt caps.
type StrokeStyle struct {
	Width float64 // in user units; 0 means 1
	Join  Join
	Cap   Cap
	// MiterLimit bounds the ratio of miter length to half the width before
	// a miter join falls back to a bevel; 0 or negative means 10.
	MiterLimit float64
	// Dash alternates the lengths of dashes and gaps, in user units,
	// starting with a dash; an odd count is repeated to make it even.
	// Empty means solid, as does a pattern with a negative or non-finite
	// entry or only zeros (the HTML canvas's setLineDash rules). Each
	// subpath starts the pattern afresh, DashOffset into it, and caps
	// apply to every dash.
	Dash       []float64
	DashOffset float64
}

// Stroke draws the outline of p. The width is in user units, so the
// current transform scales and skews it.
func (s *Surface) Stroke(p *Path, st StrokeStyle, paint Paint) {
	if p == nil || p.Empty() {
		return
	}
	if paint == nil {
		return
	}
	s.composePolys(strokeOutline(p, st, s.st.xf, s.tol()), NonZero, paint)
}

// strokeOutline returns the device polygons whose non-zero union is the
// stroke of p under m, flattened to tol device pixels. There are none
// when m has no usable scale.
func strokeOutline(p *Path, st StrokeStyle, m Affine, tol float64) []polyline {
	sc := m.scale()
	if sc == 0 || math.IsNaN(sc) || math.IsInf(sc, 0) {
		return nil
	}
	tol /= sc
	polys := strokePolys(dashLines(p.flatten(Identity, tol), st.Dash, st.DashOffset), st, tol)
	for i := range polys {
		for j, q := range polys[i].pts {
			polys[i].pts[j] = m.Apply(q)
		}
	}
	return polys
}

// strokePolys converts polylines into fill polygons whose union is the
// stroke. Every polygon is oriented the same way so they never cancel
// under the non-zero rule, and shared edges leave no seams.
func strokePolys(lines []polyline, st StrokeStyle, tol float64) []polyline {
	hw := st.Width / 2
	if st.Width == 0 {
		hw = 0.5
	}
	if !(hw > 0) {
		return nil
	}
	limit := st.MiterLimit
	if limit <= 0 {
		limit = 10
	}
	var out []polyline
	emit := func(pts ...Point) {
		if signedArea(pts) < 0 {
			for i, j := 0, len(pts)-1; i < j; i, j = i+1, j-1 {
				pts[i], pts[j] = pts[j], pts[i]
			}
		}
		out = append(out, polyline{pts: pts, closed: true})
	}
	// Every round join or cap is a circle of up to maxCirclePts points, so
	// a path of many short dashes or segments under a wide round stroke
	// multiplies its size by hundreds. Past maxStrokePts in all, coarsen
	// the circles (to no fewer than 8 points) rather than exhaust memory.
	circles := 0
	for _, pl := range lines {
		switch n := len(pl.pts); {
		case n == 1 && st.Cap == RoundCap:
			circles++
		case n > 1:
			if st.Join == RoundJoin {
				circles += n
			}
			if st.Cap == RoundCap {
				circles += 2
			}
		}
	}
	maxN := maxCirclePts
	if circles > 0 {
		maxN = max(8, min(maxCirclePts, maxStrokePts/circles))
	}
	circle := func(c Point) { emit(circlePoly(c, hw, tol, maxN)...) }

	for _, pl := range lines {
		pts := pl.pts
		n := len(pts)
		if n == 0 {
			continue
		}
		if n == 1 {
			// A zero-length subpath draws only its caps.
			switch st.Cap {
			case RoundCap:
				circle(pts[0])
			case SquareCap:
				c := pts[0]
				emit(Pt(c.X-hw, c.Y-hw), Pt(c.X+hw, c.Y-hw), Pt(c.X+hw, c.Y+hw), Pt(c.X-hw, c.Y+hw))
			}
			continue
		}
		closed := pl.closed && n > 2
		segs := n - 1
		if closed {
			segs = n
		}
		dir := func(i int) Point { // unit direction of segment i
			a, b := pts[i%n], pts[(i+1)%n]
			d := b.Sub(a)
			return d.Mul(1 / d.Len())
		}
		for i := 0; i < segs; i++ {
			a, b := pts[i%n], pts[(i+1)%n]
			d := dir(i)
			nrm := Point{-d.Y, d.X}.Mul(hw)
			if !closed && st.Cap == SquareCap {
				if i == 0 {
					a = a.Sub(d.Mul(hw))
				}
				if i == segs-1 {
					b = b.Add(d.Mul(hw))
				}
			}
			emit(a.Add(nrm), b.Add(nrm), b.Sub(nrm), a.Sub(nrm))
		}
		// Joins at interior vertices, and at every vertex when closed.
		first, last := 1, n-1
		if closed {
			first, last = 0, n
		}
		for v := first; v < last; v++ {
			d0 := dir((v - 1 + n) % n)
			d1 := dir(v % n)
			p := pts[v%n]
			cross := d0.Cross(d1)
			if math.Abs(cross) < 1e-12 && d0.Dot(d1) > 0 {
				continue // straight on
			}
			sgn := 1.0
			if cross > 0 {
				sgn = -1
			}
			n0 := Point{-d0.Y, d0.X}.Mul(hw * sgn)
			n1 := Point{-d1.Y, d1.X}.Mul(hw * sgn)
			if st.Join == RoundJoin {
				// Only the sector outside the bend: a whole circle would show
				// past the flat end of a line that ends close by.
				turn := -sgn * math.Abs(math.Atan2(n0.Cross(n1), n0.Dot(n1)))
				emit(sector(p, n0, n1, turn, hw, tol, maxN)...)
				continue
			}
			mid := n0.Add(n1).Mul(0.5)
			ml := mid.Dot(mid)
			if st.Join == MiterJoin && ml > 0 && hw*hw/ml <= limit*limit {
				emit(p, p.Add(n0), p.Add(mid.Mul(hw*hw/ml)), p.Add(n1))
			} else {
				emit(p, p.Add(n0), p.Add(n1))
			}
		}
		if !closed && st.Cap == RoundCap {
			circle(pts[0])
			circle(pts[n-1])
		}
	}
	return out
}

const (
	maxCirclePts = 512     // points in the finest circle
	maxStrokePts = 1 << 23 // points the circles of one stroke may total
)

// circlePoly approximates a circle with chords no further than tol from
// it, using at most maxN points (and at least 8).
func circlePoly(c Point, r, tol float64, maxN int) []Point {
	pts := make([]Point, circlePts(r, tol, maxN))
	for i := range pts {
		s, co := math.Sincos(2 * math.Pi * float64(i) / float64(len(pts)))
		pts[i] = Point{c.X + r*co, c.Y + r*s}
	}
	return pts
}

// sector is the part of such a circle from c+from to c+to, turn further on.
func sector(c, from, to Point, turn, r, tol float64, maxN int) []Point {
	a := math.Atan2(from.Y, from.X)
	if math.IsNaN(turn) {
		turn = 0
	}
	n := int(math.Ceil(math.Abs(turn) / (2 * math.Pi) * float64(circlePts(r, tol, maxN))))
	pts := make([]Point, 0, n+2)
	pts = append(pts, c, c.Add(from))
	for i := 1; i < n; i++ {
		s, co := math.Sincos(a + turn*float64(i)/float64(n))
		pts = append(pts, Point{c.X + r*co, c.Y + r*s})
	}
	return append(pts, c.Add(to))
}

// circlePts is how many points circlePoly gives a circle.
func circlePts(r, tol float64, maxN int) int {
	n := 8
	if tol < r {
		// For tol/r below 1e-16 the acos is 0 and the quotient infinite;
		// converting that to int is machine-dependent, so clamp first.
		f := math.Ceil(math.Pi / math.Acos(1-tol/r))
		n = maxN
		if f < float64(maxN) {
			n = int(f)
		}
	}
	return min(max(n, 8), maxN)
}

func signedArea(pts []Point) float64 {
	var a float64
	prev := pts[len(pts)-1]
	for _, p := range pts {
		a += prev.Cross(p)
		prev = p
	}
	return a / 2
}
