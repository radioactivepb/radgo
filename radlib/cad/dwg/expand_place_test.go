package dwg

import (
	"math"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// place is where the copy in column i and row j of in puts the point p of a
// block with the base point base.
func place(in insertion, base [3]float64, i, j int, p drawing.Point) drawing.Point {
	x, y := (p.X-base[0])*in.scale[0], (p.Y-base[1])*in.scale[1]
	x, y = x+float64(i)*in.col, y+float64(j)*in.row
	s, c := math.Sincos(in.rot)
	x, y = in.at[0]+c*x-s*y, in.at[1]+s*x+c*y
	if in.ext[2] < 0 { // the arbitrary axis algorithm gives X (-1,0,0), Y (0,1,0)
		x = -x
	}
	return drawing.Point{X: x, Y: y}
}

// shape is an entity of a block, and points along it from end to end.
type shape struct {
	part   part
	points []drawing.Point
}

func someShapes(rnd *rand.Rand) (ss []shape) {
	num := func() float64 { return math.Round((rnd.Float64()*20-10)*1000) / 1000 }
	arc := func(x, y, r, a1, sweep float64) (ps []drawing.Point) {
		for k := range 17 {
			s, c := math.Sincos(a1 + sweep*float64(k)/16)
			ps = append(ps, drawing.Point{X: x + r*c, Y: y + r*s})
		}
		return ps
	}
	x, y, x2, y2 := num(), num(), num(), num()
	ss = append(ss, shape{linePart(x, y, x2, y2), []drawing.Point{{X: x, Y: y}, {X: x2, Y: y2}}})
	cx, cy, r := num(), num(), 0.5+rnd.Float64()*5
	ss = append(ss, shape{simple(typeCircle, func(m *bitWriter) {
		m.bd3(cx, cy, 0)
		m.bd(r)
		m.bt(0)
		m.beDefault()
	}), arc(cx, cy, r, 0, 2*math.Pi)})
	a1, sweep := rnd.Float64()*6, 0.1+rnd.Float64()*6
	a2 := math.Mod(a1+sweep, 2*math.Pi)
	ss = append(ss, shape{simple(typeArc, func(m *bitWriter) {
		m.bd3(cx, cy, 0)
		m.bd(r)
		m.bt(0)
		m.beDefault()
		m.bd(a1)
		m.bd(a2)
	}), arc(cx, cy, r, a1, sweep)})
	// A HATCH of one arc and its chord.
	sweep = 0.1 + rnd.Float64()*6
	ps := arc(cx, cy, r, a1, sweep)
	ss = append(ss, shape{edgeHatch(true, 2, func(m *bitWriter) {
		m.rc(2)
		m.rd2(cx, cy)
		m.bd(r)
		m.bd(a1)
		m.bd(a1 + sweep)
		m.bit(true)
		m.rc(1)
		m.rd2(ps[16].X, ps[16].Y)
		m.rd2(ps[0].X, ps[0].Y)
	}), ps})
	return ss
}

// farFrom is how far p is from e.
func farFrom(p drawing.Point, e drawing.Entity) float64 {
	outline := func(vs []drawing.Vertex) float64 {
		d := math.Inf(1)
		for i, v := range vs {
			d = min(d, distTo(p, v.P, vs[(i+1)%len(vs)].P, v.Bulge))
		}
		return d
	}
	switch e := e.(type) {
	case *drawing.Line:
		return distTo(p, e.P1, e.P2, 0)
	case *drawing.Circle:
		return math.Abs(p.Sub(e.Center).Len() - e.Radius)
	case *drawing.Arc:
		q := p.Sub(e.Center)
		a := math.Atan2(q.Y, q.X) * 180 / math.Pi
		return max(math.Abs(q.Len()-e.Radius), outside(a, e.StartAngle, e.EndAngle, 360)*e.Radius)
	case *drawing.Ellipse:
		ml := e.MajorAxis.Len()
		q := p.Sub(e.Center)
		u, v := q.Dot(e.MajorAxis)/ml/ml, e.MajorAxis.Cross(q)/ml/ml/e.Ratio
		return max(math.Abs(math.Hypot(u, v)-1), outside(math.Atan2(v, u), e.StartParam, e.EndParam, 2*math.Pi)) * ml
	case *drawing.Hatch:
		return outline(e.Loops[0])
	}
	return math.Inf(1)
}

// outside is how far the angle a is outside of a1 to a2, in full turns of turn.
func outside(a, a1, a2, turn float64) float64 {
	sweep := a2 - a1
	if sweep <= 0 {
		sweep += turn
	}
	d := math.Mod(a-a1, turn)
	if d < 0 {
		d += turn
	}
	if d <= sweep {
		return 0
	}
	return min(d-sweep, turn-d) / turn * 2 * math.Pi
}

// endPoints are the two ends of e, if it has some.
func endPoints(e drawing.Entity) []drawing.Point {
	switch e := e.(type) {
	case *drawing.Line:
		return []drawing.Point{e.P1, e.P2}
	case *drawing.Arc:
		at := func(a float64) drawing.Point {
			s, c := math.Sincos(a * math.Pi / 180)
			return e.Center.Add(drawing.Point{X: e.Radius * c, Y: e.Radius * s})
		}
		return []drawing.Point{at(e.StartAngle), at(e.EndAngle)}
	case *drawing.Ellipse:
		if e.EndParam-e.StartParam >= 2*math.Pi-1e-12 {
			return nil
		}
		at := func(a float64) drawing.Point {
			s, c := math.Sincos(a)
			m := e.MajorAxis
			return e.Center.Add(m.Scale(c)).Add(drawing.Point{X: -m.Y, Y: m.X}.Scale(s * e.Ratio))
		}
		return []drawing.Point{at(e.StartParam), at(e.EndParam)}
	}
	return nil
}

// Blocks in blocks at random, turned, scaled apart in x and y, mirrored, with
// a base point and in arrays: every entity is where the arithmetic says.
func TestExpandPlaces(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(1, 2))
	rounds := 120
	if quick() {
		rounds = 12
	}
	for round := range rounds {
		x := newBlockFile(t, allVersions[round%len(allVersions)])
		var wants [][]drawing.Point
		var parts []part
		for _, s := range someShapes(rnd) {
			parts = append(parts, s.part)
			wants = append(wants, s.points)
		}
		size := 20.0
		for range 1 + rnd.IntN(3) {
			num := func() float64 { return rnd.Float64()*20 - 10 }
			factor := func() float64 {
				f := math.Exp(rnd.Float64()*2 - 1)
				if rnd.IntN(3) == 0 {
					f = -f
				}
				return f
			}
			base := [3]float64{num(), num(), 0}
			in := insertion{at: [3]float64{num(), num(), 0}, scale: [3]float64{factor(), 1, 1}, rot: rnd.Float64() * 7, ext: [3]float64{0, 0, 1}}
			switch rnd.IntN(3) {
			case 0:
				in.scale[1], in.scale[2] = in.scale[0], in.scale[0]
			case 1:
				in.scale[1], in.scale[2] = -in.scale[0], in.scale[0]
			case 2:
				in.scale[1], in.scale[2] = factor(), factor()
			}
			if rnd.IntN(3) == 0 {
				in.ext[2] = -1
			}
			cols, rows := 1, 1
			if rnd.IntN(3) == 0 {
				cols, rows = 1+rnd.IntN(3), 1+rnd.IntN(3)
				in.cols, in.rows, in.col, in.row = int16(cols), int16(rows), num(), num()
			}
			in.block = x.block("B", base, parts...)
			parts = []part{in.part()}
			var next [][]drawing.Point
			for j := range rows {
				for i := range cols {
					for _, w := range wants {
						ps := make([]drawing.Point, len(w))
						for k, p := range w {
							ps[k] = place(in, base, i, j, p)
							size = max(size, ps[k].Len())
						}
						next = append(next, ps)
					}
				}
			}
			wants = next
		}
		x.model(parts[0])
		d, left, err := expanding(x.file(t), ReadOptions{})
		if err != nil || len(left) > 0 || len(d.Entities) != len(wants) {
			t.Fatalf("round %d: %d entities, want %d, without %v: %v", round, len(d.Entities), len(wants), left, err)
		}
		for i, w := range wants {
			e := d.Entities[i]
			tol := 1e-7 * size
			if _, ok := e.(*drawing.Hatch); ok {
				tol = 1e-3 * size // arcs stand for a part of an ellipse
			}
			for _, p := range w {
				if f := farFrom(p, e); !(f <= tol) {
					t.Fatalf("round %d, entity %d: %v is %g from %T %+v", round, i, p, f, e, e)
				}
			}
			first, last := w[0], w[len(w)-1]
			if es := endPoints(e); es != nil &&
				!(es[0].Sub(first).Len() <= tol && es[1].Sub(last).Len() <= tol) &&
				!(es[1].Sub(first).Len() <= tol && es[0].Sub(last).Len() <= tol) {
				t.Fatalf("round %d, entity %d: ends %v, want %v and %v", round, i, es, first, last)
			}
		}
	}
}

// distTo is the distance of p from the segment from a to b with a bulge.
func distTo(p, a, b drawing.Point, bulge float64) float64 {
	chord := b.Sub(a)
	if bulge == 0 {
		t := 0.0
		if l := chord.Dot(chord); l > 0 {
			t = min(max(p.Sub(a).Dot(chord)/l, 0), 1)
		}
		return p.Dist(a.Add(chord.Scale(t)))
	}
	c := a.Add(chord.Scale(0.5)).Add(drawing.Point{X: -chord.Y, Y: chord.X}.Scale((1 - bulge*bulge) / (4 * bulge)))
	turned := math.Atan2(p.Y-c.Y, p.X-c.X) - math.Atan2(a.Y-c.Y, a.X-c.X)
	if bulge < 0 {
		turned = -turned
	}
	if turned = math.Mod(turned+4*math.Pi, 2*math.Pi); turned <= 4*math.Atan(math.Abs(bulge)) {
		return math.Abs(p.Dist(c) - a.Dist(c))
	}
	return min(p.Dist(a), p.Dist(b))
}
