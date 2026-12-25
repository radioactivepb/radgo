package expand

import (
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/arcsweep"
)

// Matrix maps (x, y) to (A·x + C·y + E, B·x + D·y + F): (A, B) and (C, D)
// are where the x and y axes go.
type Matrix struct{ A, B, C, D, E, F float64 }

// Identity maps every point to itself.
var Identity = Matrix{A: 1, D: 1}

// Translate moves by p.
func Translate(p drawing.Point) Matrix { return Matrix{A: 1, D: 1, E: p.X, F: p.Y} }

// Mul returns the matrix that applies n and then m.
func (m Matrix) Mul(n Matrix) Matrix {
	x, y := m.vec(n.A, n.B), m.vec(n.C, n.D)
	o := m.Apply(drawing.Point{X: n.E, Y: n.F})
	return Matrix{x.X, x.Y, y.X, y.Y, o.X, o.Y}
}

// Apply maps a point.
func (m Matrix) Apply(p drawing.Point) drawing.Point {
	return drawing.Point{X: m.A*p.X + m.C*p.Y + m.E, Y: m.B*p.X + m.D*p.Y + m.F}
}

func (m Matrix) vec(x, y float64) drawing.Point {
	return drawing.Point{X: m.A*x + m.C*y, Y: m.B*x + m.D*y}
}

func (m Matrix) det() float64 { return m.A*m.D - m.B*m.C }

// Valid reports whether m is finite and keeps areas: a scale of zero
// flattens what it maps.
func (m Matrix) Valid() bool {
	d := m.det()
	return d != 0 && finite(d, m.A, m.B, m.C, m.D, m.E, m.F)
}

// uniform reports whether m keeps shapes: circles stay circles.
func (m Matrix) uniform() bool {
	x, y := m.A*m.A+m.B*m.B, m.C*m.C+m.D*m.D
	const eps = 1e-9
	return math.Abs(x-y) <= eps*(x+y) && math.Abs(m.A*m.C+m.B*m.D) <= eps*(x+y)
}

func finite(f ...float64) bool {
	for _, x := range f {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

// Sincos returns the sine and cosine of an angle in degrees, exact at the
// quarter turns.
func Sincos(deg float64) (sin, cos float64) {
	switch math.Mod(deg, 360) {
	case 0:
		return 0, 1
	case 90, -270:
		return 1, 0
	case 180, -180:
		return 0, -1
	case 270, -90:
		return -1, 0
	}
	return math.Sincos(deg * math.Pi / 180)
}

// angle returns the direction of p in degrees, exact on the axes.
func angle(p drawing.Point) float64 {
	switch {
	case p.Y == 0 && p.X > 0:
		return 0
	case p.Y == 0 && p.X < 0:
		return 180
	}
	return math.Atan2(p.Y, p.X) * 180 / math.Pi
}

// turn reduces an angle in degrees to [0, 360).
func turn(a float64) float64 {
	a = math.Mod(a, 360)
	if a < 0 {
		a += 360
	}
	if a >= 360 {
		a = 0
	}
	return a
}

// arcSteps is how many circular arcs stand for a full elliptical turn of a
// polyline or hatch outline. Each goes through three points of the
// ellipse: they stray from it by about 0.0001 of the major axis.
const arcSteps = 32

// steps returns how many arcs a segment of the given bulge becomes.
func steps(bulge float64) int {
	return max(1, int(math.Ceil(math.Abs(math.Atan(bulge))*4/(2*math.Pi)*arcSteps)))
}

// cost returns how many loops, vertices, control points and knots the copy
// of e that [Transform] makes holds at most.
func cost(e drawing.Entity, m Matrix) int {
	outline := func(vs []drawing.Vertex, closed bool) int {
		n := len(vs)
		if !m.uniform() {
			for i, v := range vs {
				if v.Bulge != 0 && (closed || i < len(vs)-1) {
					n += steps(v.Bulge) - 1
				}
			}
		}
		return n
	}
	switch e := e.(type) {
	case *drawing.Polyline:
		return outline(e.Vertices, e.Closed)
	case *drawing.Hatch:
		n := len(e.Loops)
		for _, l := range e.Loops {
			n += outline(l, true)
		}
		return n
	case *drawing.Spline:
		return len(e.ControlPoints) + len(e.Knots)
	}
	return 0
}

// Transform returns a copy of e mapped by m, which must be Valid, or nil
// when the result has no size or a number too large to hold. Circles and
// arcs become ellipses under a scale that differs in x and y; the arcs of
// polylines and hatches become several each. A polyline's width takes the
// mean scale. Text that would come out mirrored stays readable, over the
// same box.
func Transform(e drawing.Entity, m Matrix) drawing.Entity {
	var out drawing.Entity
	ok := true
	switch e := e.(type) {
	case *drawing.Line:
		c := *e
		c.P1, c.P2 = m.Apply(e.P1), m.Apply(e.P2)
		ok = finite(c.P1.X, c.P1.Y, c.P2.X, c.P2.Y)
		out = &c
	case *drawing.Polyline:
		c := *e
		c.LineWidth *= math.Sqrt(math.Abs(m.det()))
		c.Vertices = m.outline(e.Vertices, e.Closed)
		ok = finite(c.LineWidth) && finiteVertices(c.Vertices)
		out = &c
	case *drawing.Circle:
		if !m.uniform() {
			return projected(e.Style, m, e.Center, drawing.Point{X: e.Radius}, drawing.Point{Y: e.Radius}, 0, 2*math.Pi, true)
		}
		c := *e
		c.Center, c.Radius = m.Apply(e.Center), e.Radius*math.Hypot(m.A, m.B)
		ok = finite(c.Center.X, c.Center.Y, c.Radius)
		out = &c
	case *drawing.Arc:
		sweep := arcsweep.Sweep(e.StartAngle, e.EndAngle)
		if !m.uniform() {
			return projected(e.Style, m, e.Center, drawing.Point{X: e.Radius}, drawing.Point{Y: e.Radius},
				e.StartAngle*math.Pi/180, sweep*math.Pi/180, sweep >= 360)
		}
		c := *e
		c.Center, c.Radius = m.Apply(e.Center), e.Radius*math.Hypot(m.A, m.B)
		if a := angle(m.vec(1, 0)); m.det() < 0 {
			// The angle t goes to a-t, and the direction turns.
			c.StartAngle = turn(a - e.StartAngle - sweep)
			c.EndAngle = c.StartAngle + sweep
		} else if a != 0 {
			c.StartAngle = turn(e.StartAngle + a)
			c.EndAngle = c.StartAngle + sweep
		}
		ok = finite(c.Center.X, c.Center.Y, c.Radius, c.StartAngle, c.EndAngle)
		out = &c
	case *drawing.Ellipse:
		if m.uniform() && m.det() > 0 {
			c := *e
			c.Center, c.MajorAxis = m.Apply(e.Center), m.vec(e.MajorAxis.X, e.MajorAxis.Y)
			ok = finite(c.Center.X, c.Center.Y, c.MajorAxis.X, c.MajorAxis.Y)
			out = &c
			break
		}
		sweep, full := ParamSweep(e.StartParam, e.EndParam)
		minor := drawing.Point{X: -e.MajorAxis.Y * e.Ratio, Y: e.MajorAxis.X * e.Ratio}
		return projected(e.Style, m, e.Center, e.MajorAxis, minor, e.StartParam, sweep, full)
	case *drawing.Spline:
		c := *e
		c.Knots = append([]float64(nil), e.Knots...)
		c.ControlPoints = make([]drawing.Point, len(e.ControlPoints))
		for i, p := range e.ControlPoints {
			c.ControlPoints[i] = m.Apply(p)
			ok = ok && finite(c.ControlPoints[i].X, c.ControlPoints[i].Y)
		}
		out = &c
	case *drawing.Hatch:
		c := *e
		c.Loops = make([][]drawing.Vertex, len(e.Loops))
		for i, l := range e.Loops {
			c.Loops[i] = m.outline(l, true)
			ok = ok && finiteVertices(c.Loops[i])
		}
		out = &c
	case *drawing.Text:
		c := *e
		ok = m.text(&c)
		out = &c
	}
	if !ok {
		return nil
	}
	return out
}

func finiteVertices(vs []drawing.Vertex) bool {
	for _, v := range vs {
		if !finite(v.P.X, v.P.Y, v.Bulge) {
			return false
		}
	}
	return true
}

func projected(st drawing.Style, m Matrix, c, u, v drawing.Point, start, sweep float64, full bool) drawing.Entity {
	e := ProjectEllipse(st, m.Apply(c), m.vec(u.X, u.Y), m.vec(v.X, v.Y), start, sweep, full)
	if e == nil || !finite(e.Center.X, e.Center.Y, e.MajorAxis.X, e.MajorAxis.Y, e.Ratio, e.StartParam, e.EndParam) {
		return nil
	}
	return e
}

// outline maps the vertices of a polyline or a hatch loop.
func (m Matrix) outline(vs []drawing.Vertex, closed bool) []drawing.Vertex {
	sign := 1.0
	if m.det() < 0 {
		sign = -1
	}
	uniform := m.uniform()
	out := make([]drawing.Vertex, 0, len(vs))
	for i, v := range vs {
		w := drawing.Vertex{P: m.Apply(v.P), Bulge: sign * v.Bulge}
		if v.Bulge == 0 {
			w.Bulge = 0 // not -0
		}
		last := i == len(vs)-1
		if uniform || v.Bulge == 0 || (last && !closed) {
			out = append(out, w)
			continue
		}
		next := vs[(i+1)%len(vs)].P
		if next == v.P || math.Abs(v.Bulge) < 1e-9 {
			w.Bulge = 0
			out = append(out, w)
			continue
		}
		// at returns the point a fraction t of the way along the arc.
		c, r, a1, a2 := drawing.BulgeArc(v.P, next, v.Bulge)
		sweep := 4 * math.Atan(v.Bulge)
		start := a1
		if v.Bulge < 0 {
			start = a2
		}
		at := func(t float64) drawing.Point {
			s, k := math.Sincos(start*math.Pi/180 + t*sweep)
			return m.Apply(drawing.Point{X: c.X + r*k, Y: c.Y + r*s})
		}
		n := steps(v.Bulge)
		p := w.P
		for j := 0; j < n; j++ {
			q := m.Apply(next)
			if j < n-1 {
				q = at(float64(j+1) / float64(n))
			}
			mid := at((float64(j) + 0.5) / float64(n))
			out = append(out, drawing.Vertex{P: p, Bulge: bulgeThrough(p, mid, q)})
			p = q
		}
	}
	return out
}

// bulgeThrough returns the bulge of the arc from p to q through mid: the
// path turns at mid by half the arc's sweep.
func bulgeThrough(p, mid, q drawing.Point) float64 {
	a, b := mid.Sub(p), q.Sub(mid)
	return math.Tan(math.Atan2(a.Cross(b), a.Dot(b)) / 2)
}

// text maps a text in place; ok is false when it has no size left.
func (m Matrix) text(t *drawing.Text) (ok bool) {
	t.Insert, t.Align = m.Apply(t.Insert), m.Apply(t.Align)
	ws := t.WidthScale
	if !(ws > 0) {
		ws = 1
	}
	// x is the width of a letter as wide as text of height 1 is high,
	// along the baseline; y is its slanted up stroke.
	s, c := Sincos(t.Rotation)
	slant := math.Tan(t.Oblique * math.Pi / 180)
	// The letters of a text that is mirrored one way lean the other way. The
	// rest of the sum is the same for it.
	lean := 1.0
	if t.Backwards != t.UpsideDown {
		lean = -1
	}
	slant *= lean
	if m.det() < 0 {
		// Mirrored letters: read the baseline the other way, so that they
		// are upright over the same box and lean as before, and anchor the
		// other end.
		slant = -slant
		SwapAlign(t)
	}
	x := m.vec(c*ws, s*ws)
	y := m.vec(-s+slant*c, c+slant*s)
	if m.det() < 0 {
		x = x.Scale(-1)
	}
	xl := x.Len()
	up := x.Cross(y) / xl
	if !(xl > 0) || !(up > 0) {
		return false
	}
	if m.uniform() {
		// Only the angle and the size change; keep the rest exact.
		up = math.Hypot(m.A, m.B)
	} else {
		t.WidthScale = xl / up
		t.Oblique = lean * math.Atan2(x.Dot(y)/xl, up) * 180 / math.Pi
	}
	t.Height *= up
	if m.A != 1 || m.B != 0 || m.C != 0 || m.D <= 0 {
		t.Rotation = turn(angle(x))
	}
	return finite(t.Insert.X, t.Insert.Y, t.Align.X, t.Align.Y, t.Height, t.Rotation, t.WidthScale, t.Oblique)
}

// SwapAlign turns the alignment of t round, for a baseline that is read
// the other way: left becomes right at the same point, and the two points
// of aligned (3) and fit text change places. Centred and middle text keep
// their point, and the vertical alignment stays.
func SwapAlign(t *drawing.Text) {
	switch t.HAlign {
	case drawing.AlignLeft:
		// Left/baseline text is anchored at Insert, any other at Align.
		if t.VAlign == 0 {
			t.Align = t.Insert
		}
		t.HAlign = drawing.AlignRight
	case drawing.AlignRight:
		if t.VAlign == 0 {
			t.Insert = t.Align
		}
		t.HAlign = drawing.AlignLeft
	case 3, drawing.AlignFit:
		t.Insert, t.Align = t.Align, t.Insert
	}
}

// ParamSweep is [arcsweep.Sweep] in radians: the counterclockwise sweep
// from start to end, and whether it is a full turn.
func ParamSweep(start, end float64) (float64, bool) {
	d := end - start
	if math.Abs(d) >= 2*math.Pi {
		return 2 * math.Pi, true
	}
	if d < 0 {
		d += 2 * math.Pi
	}
	return d, d >= 2*math.Pi
}

// ProjectEllipse returns the ellipse c + u·cos t + v·sin t for t from
// start through sweep radians (all of it when full), where u and v are
// conjugate semi-axes (the projection of perpendicular ones), as a
// drawing.Ellipse with its major axis and a counterclockwise parameter.
// It returns nil when the ellipse has no area (ratio under 1e-10).
func ProjectEllipse(st drawing.Style, c, u, v drawing.Point, start, sweep float64, full bool) *drawing.Ellipse {
	// |u cos t + v sin t|² = A + B cos 2t + C sin 2t is largest at
	// 2t0 = atan2(C, B): there the point is on the major axis.
	uu, vv, uv := u.X*u.X+u.Y*u.Y, v.X*v.X+v.Y*v.Y, u.X*v.X+u.Y*v.Y
	t0 := math.Atan2(2*uv, uu-vv) / 2
	s0, c0 := math.Sincos(t0)
	maj := drawing.Point{X: u.X*c0 + v.X*s0, Y: u.Y*c0 + v.Y*s0}
	mnr := drawing.Point{X: -u.X*s0 + v.X*c0, Y: -u.Y*s0 + v.Y*c0}
	ml := math.Hypot(maj.X, maj.Y)
	ratio := math.Hypot(mnr.X, mnr.Y) / ml
	if !(ml > 0) || !(ratio >= 1e-10) {
		return nil
	}
	ratio = math.Min(ratio, 1)
	e := &drawing.Ellipse{Style: st, Center: c, MajorAxis: maj, Ratio: ratio}
	switch {
	case full:
		e.EndParam = 2 * math.Pi
	case maj.X*mnr.Y-maj.Y*mnr.X > 0:
		// The point at t is the model's point at t-t0.
		e.StartParam = start - t0
		e.EndParam = e.StartParam + sweep
	default:
		// The minor axis is clockwise of the major: the point at t is
		// the model's point at t0-t, and the direction turns.
		e.EndParam = t0 - start
		e.StartParam = e.EndParam - sweep
	}
	return e
}
