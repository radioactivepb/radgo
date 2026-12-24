package docscan

import (
	"image"
	"math"
)

// line is an infinite line: a point on it and its unit direction.
type line struct{ px, py, dx, dy float64 }

// fitLine is the total-least-squares line through pts (at least two).
func fitLine(pts []Point) line {
	var sx, sy, sxx, syy, sxy float64
	n := float64(len(pts))
	for _, p := range pts {
		sx += p.X
		sy += p.Y
		sxx += p.X * p.X
		syy += p.Y * p.Y
		sxy += p.X * p.Y
	}
	mx, my := sx/n, sy/n
	cxx, cyy, cxy := sxx/n-mx*mx, syy/n-my*my, sxy/n-mx*my
	th := 0.5 * math.Atan2(2*cxy, cxx-cyy)
	return line{mx, my, math.Cos(th), math.Sin(th)}
}

// away is p's distance from l.
func (l line) away(p Point) float64 {
	return math.Abs(-(p.X-l.px)*l.dy + (p.Y-l.py)*l.dx)
}

// meet returns where two lines cross, and false for parallel ones.
func (l line) meet(m line) (Point, bool) {
	den := l.dx*m.dy - l.dy*m.dx
	if math.Abs(den) < 1e-6 {
		return Point{}, false
	}
	t := ((m.px-l.px)*m.dy - (m.py-l.py)*m.dx) / den
	return Point{l.px + t*l.dx, l.py + t*l.dy}, true
}

// joinSides returns the corners where neighbouring sides meet (side i
// runs from corner i to corner i+1), and false when two are parallel or
// a corner is more than limit from the one in q.
func joinSides(sides [4]line, q [4]Point, limit float64) ([4]Point, bool) {
	var out [4]Point
	for i := range out {
		p, ok := sides[(i+3)%4].meet(sides[i])
		if !ok || dist(p, q[i]) > limit {
			return q, false
		}
		out[i] = p
	}
	return out, true
}

// side is one side of an outline: its start, length, and the unit
// vectors along it and towards the inside.
type side struct {
	a              Point
	length         float64
	ux, uy, nx, ny float64
}

// sideOf returns side i of q, from corner i to corner i+1, and false
// when it has no length.
func sideOf(q [4]Point, i int) (side, bool) {
	cx, cy := 0.0, 0.0
	for _, p := range q {
		cx += p.X / 4
		cy += p.Y / 4
	}
	a, b := q[i], q[(i+1)%4]
	L := dist(a, b)
	if !(L > 0) || !finite(L) {
		return side{}, false
	}
	ux, uy := (b.X-a.X)/L, (b.Y-a.Y)/L
	nx, ny := -uy, ux
	mx, my := (a.X+b.X)/2, (a.Y+b.Y)/2
	if (cx-mx)*nx+(cy-my)*ny < 0 {
		nx, ny = -nx, -ny
	}
	return side{a, L, ux, uy, nx, ny}, true
}

// at is the point a share t of the way along the side.
func (s side) at(t float64) Point {
	t *= s.length
	return Point{s.a.X + s.ux*t, s.a.Y + s.uy*t}
}

// in moves p by d pixels towards the inside.
func (s side) in(p Point, d float64) Point { return Point{p.X + s.nx*d, p.Y + s.ny*d} }

// sideReach is how far off a fitted side, in g's pixels, its edge is
// looked for: corners may be off by a little.
func sideReach(g *image.Gray) float64 {
	return math.Max(3, float64(max(g.Rect.Dx(), g.Rect.Dy()))/800)
}

// levelAt is g's level at p, which must be in the image; outside it is
// white.
func levelAt(g *image.Gray, p Point) float64 {
	return float64(bilinear(g, g.Rect.Dx(), g.Rect.Dy(), p.X-0.5, p.Y-0.5))
}

func inImage(g *image.Gray, p Point) bool {
	return p.X >= 0 && p.Y >= 0 && p.X <= float64(g.Rect.Dx()) && p.Y <= float64(g.Rect.Dy())
}

// probeFits reports whether all that step looks at lies in the image.
func (s side) probeFits(g *image.Gray, p Point, reach float64) bool {
	far := reach + 6
	return inImage(g, s.in(p, -far)) && inImage(g, s.in(p, far))
}

// step returns the largest dark-to-bright step (outside to inside)
// within reach pixels of p, the levels inside and outside it, and how
// far it is from p. A step is measured between the means of 2 to 6
// pixels either side, so the gradual edge of a shadow gives a small one.
// Positions are tried every by pixels.
func (s side) step(g *image.Gray, p Point, reach, by float64) (step, in, out, off float64) {
	step = math.Inf(-1)
	for d := -reach; d <= reach; d += by {
		i, o := 0.0, 0.0
		for e := 2.0; e <= 6; e++ {
			i += levelAt(g, s.in(p, d+e))
			o += levelAt(g, s.in(p, d-e))
		}
		i, o = i/5, o/5
		if i-o > step {
			step, in, out, off = i-o, i, o, math.Abs(d)
		}
	}
	return step, in, out, off
}

// edgeSamples is the most points edgePoints returns.
const edgeSamples = 60

// edgePoints looks for the side's edge in g: the strongest
// dark-to-bright step (outside to inside) within reach pixels at up to
// edgeSamples places along it, leaving out the ends and the places
// where the step is not over minStep levels.
func (s side) edgePoints(g *image.Gray, reach, minStep float64) []Point {
	pts := make([]Point, 0, edgeSamples)
	for k := range edgeSamples {
		p := s.at(0.15 + 0.7*float64(k)/(edgeSamples-1))
		best, bestD := -1.0, 0.0
		for d := -reach; d <= reach; d += 0.5 {
			// smoothed step: mean of 3 samples in, minus 3 out
			in, out := 0.0, 0.0
			for e := 1.0; e <= 3; e++ {
				in += levelAt(g, s.in(p, d+e))
				out += levelAt(g, s.in(p, d-e))
			}
			if st := in/3 - out/3; st > best {
				best, bestD = st, d
			}
		}
		if best > minStep {
			pts = append(pts, s.in(p, bestD))
		}
	}
	return pts
}
