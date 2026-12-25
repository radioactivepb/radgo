package render

import (
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// seg is a straight line from a to d, or a cubic Bézier curve with the
// control points b and c.
type seg struct {
	a, b, c, d drawing.Point
	curve      bool
}

// box returns a rectangle around s and its control points.
func (s *seg) box() rect {
	r := rect{s.a, s.a}
	r.add(s.d)
	if s.curve {
		r.add(s.b)
		r.add(s.c)
	}
	return r
}

// tight returns the bounds of s.
func (s *seg) tight() rect {
	r := rect{s.a, s.a}
	r.add(s.d)
	if !s.curve {
		return r
	}
	extremes := func(a, b, c, d float64) {
		// The derivative is a quadratic in t.
		x, y, z := d-3*c+3*b-a, 2*(c-2*b+a), b-a
		q := math.Sqrt(max(y*y-4*x*z, 0))
		w := -(y + math.Copysign(q, y)) / 2
		for _, t := range [2]float64{w / x, z / w} {
			if t > 0 && t < 1 {
				r.add(s.at(t))
			}
		}
	}
	extremes(s.a.X, s.b.X, s.c.X, s.d.X)
	extremes(s.a.Y, s.b.Y, s.c.Y, s.d.Y)
	return r
}

// at returns the point at t, exactly an end at 0 and 1.
func (s *seg) at(t float64) drawing.Point {
	switch {
	case t <= 0:
		return s.a
	case t >= 1:
		return s.d
	case !s.curve:
		return s.a.Lerp(s.d, t)
	}
	u := 1 - t
	return s.a.Scale(u * u * u).Add(s.b.Scale(3 * u * u * t)).Add(s.c.Scale(3 * u * t * t)).Add(s.d.Scale(t * t * t))
}

// dir returns the derivative at t.
func (s *seg) dir(t float64) drawing.Point {
	if !s.curve {
		return s.d.Sub(s.a)
	}
	u := 1 - t
	return s.b.Sub(s.a).Scale(3 * u * u).Add(s.c.Sub(s.b).Scale(6 * u * t)).Add(s.d.Sub(s.c).Scale(3 * t * t))
}

// split cuts s in two at t.
func (s *seg) split(t float64) (x, y seg) {
	if !s.curve {
		m := s.at(t)
		return seg{a: s.a, d: m}, seg{a: m, d: s.d}
	}
	ab, bc, cd := s.a.Lerp(s.b, t), s.b.Lerp(s.c, t), s.c.Lerp(s.d, t)
	abc, bcd := ab.Lerp(bc, t), bc.Lerp(cd, t)
	m := s.at(t)
	return seg{s.a, ab, abc, m, true}, seg{m, bcd, cd, s.d, true}
}

// part returns s from t0 to t1.
func (s *seg) part(t0, t1 float64) seg {
	a, d := s.at(t0), s.at(t1)
	if !s.curve {
		return seg{a: a, d: d}
	}
	k := (min(t1, 1) - max(t0, 0)) / 3
	return seg{a, a.Add(s.dir(max(t0, 0)).Scale(k)), d.Sub(s.dir(min(t1, 1)).Scale(k)), d, true}
}

// clip returns the part of the straight line s that is in r.
func (s *seg) clip(r rect) (t0, t1 float64, ok bool) {
	t0, t1 = 0, 1
	d := s.d.Sub(s.a)
	for _, e := range [4][2]float64{ // how fast it leaves through a side, and how far that is
		{-d.X, s.a.X - r.min.X}, {d.X, r.max.X - s.a.X},
		{-d.Y, s.a.Y - r.min.Y}, {d.Y, r.max.Y - s.a.Y},
	} {
		switch v, q := e[0], e[1]; {
		case v == 0:
			if q < 0 {
				return 0, 0, false
			}
		case v < 0:
			t0 = max(t0, q/v)
		default:
			t1 = min(t1, q/v)
		}
	}
	return t0, t1, t0 <= t1
}

// lengths tells how long a curve is from its start to each 16th of its
// parameter.
type lengths [17]float64

// length returns how long s is, and fills in tab if it is not nil.
func (s *seg) length(tab *lengths) float64 {
	if !s.curve {
		long := s.a.Dist(s.d)
		if tab != nil {
			for i := range tab {
				tab[i] = long * float64(i) / float64(len(tab)-1)
			}
		}
		return long
	}
	const n = 16                    // len(tab)-1
	const off = 0.28867513459481287 // Gauss's rule with two points
	sum := 0.0
	for i := range n {
		mid := float64(i) + 0.5
		sum += (s.dir((mid-off)/n).Len() + s.dir((mid+off)/n).Len()) / (2 * n)
		if tab != nil {
			tab[i+1] = sum
		}
	}
	return sum
}

// to returns the length up to t.
func (l *lengths) to(t float64) float64 {
	n := len(l) - 1
	i := min(int(t*float64(n)), n-1)
	return l[i] + (l[i+1]-l[i])*(t*float64(n)-float64(i))
}

// at returns the parameter where the curve is v long.
func (l *lengths) at(v float64) float64 {
	n := len(l) - 1
	for i := range n {
		if v <= l[i+1] {
			if d := l[i+1] - l[i]; d > 0 {
				return (float64(i) + max(v-l[i], 0)/d) / float64(n)
			}
			return float64(i) / float64(n)
		}
	}
	return 1
}

// cut returns the part of the closed outline pts inside r, by Sutherland and
// Hodgman's method. Outside r it may run along the sides of r. It uses pts and
// spare as space to work in.
func cut(pts []drawing.Point, spare *[]drawing.Point, r rect) []drawing.Point {
	in, out := pts, (*spare)[:0]
	for side := range 4 {
		// over returns how far q is inside the side.
		over := func(q drawing.Point) float64 {
			switch side {
			case 0:
				return q.X - r.min.X
			case 1:
				return r.max.X - q.X
			case 2:
				return q.Y - r.min.Y
			}
			return r.max.Y - q.Y
		}
		if len(in) == 0 {
			break
		}
		prev := in[len(in)-1]
		was := over(prev)
		for _, q := range in {
			now := over(q)
			if (was < 0) != (now < 0) {
				// It is on the side, however far away the ends are: off it
				// by rounding, it could end up beyond the view.
				m := prev.Lerp(q, was/(was-now))
				switch side {
				case 0:
					m.X = r.min.X
				case 1:
					m.X = r.max.X
				case 2:
					m.Y = r.min.Y
				default:
					m.Y = r.max.Y
				}
				out = append(out, m)
			}
			if now >= 0 {
				out = append(out, q)
			}
			prev, was = q, now
		}
		in, out = out, in[:0]
	}
	*spare = out[:0]
	return in
}
