package render

import (
	"context"
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// plotter turns entities into lines and curves in canvas units, leaves out
// what the view doesn't show, and gives the rest to a pen. With measure set
// it works in drawing units and only notes how far they reach.
type plotter struct {
	ctx     context.Context
	d       *drawing.Drawing
	o       *Options
	st      *styles
	measure *rect
	pen     pen

	// A point p is at origin + (p-center)*scale, with y times up.
	center, origin drawing.Point
	scale, up      float64

	view     rect    // what can be seen
	dev      float64 // pixels per canvas unit
	mm       float64 // canvas units per millimetre of paper
	minWidth float64

	// Of the entity in hand.
	look  look
	reach rect // the view and as much around it as the line is wide
	room  rect // what coordinates may be given to the canvas
	fit   dashes

	dashed int // dashes drawn so far
	ticks  int
	err    error // of ctx
	pts    []drawing.Point
	pts2   []drawing.Point
}

func newPlotter(ctx context.Context, d *drawing.Drawing, o *Options) *plotter {
	return &plotter{ctx: ctx, d: d, o: o, st: newStyles(d, o)}
}

// stop reports whether ctx has ended. It is called for each piece of work.
func (p *plotter) stop() bool {
	if p.ticks++; p.ticks&1023 == 0 && p.err == nil {
		p.err = p.ctx.Err()
	}
	return p.err != nil
}

// all goes through the entities.
func (p *plotter) all() error {
	if err := p.ctx.Err(); err != nil {
		return err
	}
	for _, e := range p.d.Entities {
		if p.stop() {
			return p.err
		}
		p.entity(e)
	}
	return p.err
}

// at returns where q is on the canvas.
func (p *plotter) at(q drawing.Point) drawing.Point {
	return p.origin.Add(p.vec(q.Sub(p.center)))
}

// vec is at for a vector.
func (p *plotter) vec(q drawing.Point) drawing.Point {
	return drawing.Point{X: q.X * p.scale, Y: q.Y * p.scale * p.up}
}

func badPoint(q drawing.Point) bool { return bad(q.X, q.Y) }

func (p *plotter) entity(e drawing.Entity) {
	switch e := e.(type) {
	case *drawing.Line:
		if e != nil && !badPoint(e.P1) && !badPoint(e.P2) && p.start(&e.Style, 0) {
			a, b := p.at(e.P1), p.at(e.P2)
			if w := p.pen.brush.width; p.measure == nil && a.Dist(b) < w/2 {
				p.dot(a, drawing.Point{X: 1}, w) // plotted as a dot
				return
			}
			p.unit(func(f func(*seg) bool) { f(&seg{a: a, d: b}) }, false)
			p.pen.lift(false)
		}
	case *drawing.Circle:
		if e != nil && e.Radius > 0 {
			p.ellipse(&e.Style, e.Center, drawing.Point{X: e.Radius}, drawing.Point{Y: e.Radius}, 0, 2*math.Pi)
		}
	case *drawing.Arc:
		if e == nil || !(e.Radius > 0) || bad(e.StartAngle, e.EndAngle) {
			return
		}
		sweep := e.EndAngle - e.StartAngle
		if math.Abs(sweep) >= 360 {
			sweep = 360
		} else if sweep < 0 {
			sweep += 360
		}
		p.ellipse(&e.Style, e.Center, drawing.Point{X: e.Radius}, drawing.Point{Y: e.Radius},
			math.Mod(e.StartAngle, 360)*math.Pi/180, sweep*math.Pi/180)
	case *drawing.Ellipse:
		if e == nil || !(e.Ratio >= 1e-10) || bad(e.StartParam, e.EndParam) {
			return
		}
		sweep := e.EndParam - e.StartParam
		if math.Abs(sweep) >= 2*math.Pi-1e-9 {
			sweep = 2 * math.Pi
		} else if sweep < 0 {
			sweep += 2 * math.Pi
		}
		m := e.MajorAxis
		p.ellipse(&e.Style, e.Center, m, drawing.Point{X: -m.Y * e.Ratio, Y: m.X * e.Ratio}, math.Mod(e.StartParam, 2*math.Pi), sweep)
	case *drawing.Polyline:
		if e != nil && len(e.Vertices) >= 2 && p.start(&e.Style, e.LineWidth) {
			p.polyline(e)
		}
	case *drawing.Spline:
		if e != nil && goodSpline(e) && p.start(&e.Style, 0) {
			p.unit(func(f func(*seg) bool) { p.spline(e, f) }, false)
			p.pen.lift(false)
		}
	case *drawing.Hatch:
		if e != nil {
			p.hatch(e)
		}
	case *drawing.Text:
		if e != nil {
			p.text(e)
		}
	}
}

// start readies the pen for an entity of lines, and reports whether it is on
// a layer that shows. wide is the width of a polyline in drawing units.
func (p *plotter) start(st *drawing.Style, wide float64) bool {
	k, ok := p.st.look(st)
	if !ok {
		return false
	}
	p.look = k
	if !(wide > 0) || bad(wide) {
		wide = 0
	}
	if p.measure != nil {
		p.pen.brush.width = wide
		return true
	}
	b := brush{color: k.color, width: p.minWidth}
	if !p.o.Hairlines {
		b.width = max(b.width, float64(k.weight)/100*p.mm)
	}
	switch {
	case wide > 0:
		b.width = max(p.minWidth, min(wide*p.scale, 1<<20))
	case k.lt == nil && b.width*p.dev > 1.5:
		b.round = true
	}
	p.pen.set(b)
	p.bounds(b.width)
	return true
}

// bounds sets how far around the view lines of this width can matter.
func (p *plotter) bounds(width float64) {
	pad := 5*width + 2/p.dev // a mitred corner reaches ten times half the width
	p.reach = p.view.grow(pad)
	p.room = p.view.grow(pad + guard/p.dev)
}

func (p *plotter) polyline(e *drawing.Polyline) {
	n := len(e.Vertices)
	last := n - 1
	if e.Closed {
		last = n
	}
	a := e.Vertices[0]
	pa, badA := p.at(a.P), badPoint(a.P)
	for i := 1; i <= last; i++ {
		if p.stop() {
			return
		}
		b := e.Vertices[i%n]
		pb, badB := p.at(b.P), badPoint(b.P)
		switch {
		case badA || badB || pa == pb:
		case p.straight(pa, pb, a.Bulge):
			if s := (seg{a: pa, d: pb}); p.look.lt == nil || p.measure != nil {
				p.solid(&s)
			} else {
				p.unit(func(f func(*seg) bool) { f(&s) }, false)
			}
		default:
			bulge := a.Bulge
			p.unit(func(f func(*seg) bool) { p.bulge(pa, pb, bulge, f) }, false)
		}
		a, pa, badA = b, pb, badB
		if p.pen.n > 1<<16 {
			p.pen.flush()
		}
	}
	p.pen.lift(e.Closed)
}

// straight reports whether the arc from a to b can't be told from a line.
func (p *plotter) straight(a, b drawing.Point, bulge float64) bool {
	bulge = math.Abs(bulge)
	if !(bulge > 0) || bad(bulge) {
		return true
	}
	if p.measure != nil {
		return bulge < 1e-9
	}
	return bulge*a.Dist(b)/2*p.dev < 0.01
}

// bulge calls f with the pieces of a polyline's arc between two points of
// the canvas.
func (p *plotter) bulge(a, b drawing.Point, bulge float64, f func(*seg) bool) {
	bulge *= p.up // the canvas may be upside down
	d := b.Sub(a)
	c := a.Lerp(b, 0.5).Add(drawing.Point{X: -d.Y, Y: d.X}.Scale((1/bulge - bulge) / 4))
	m := a.Sub(c)
	n := drawing.Point{X: -m.Y, Y: m.X}
	if bulge < 0 {
		n = n.Scale(-1)
	}
	p.arc(c, m, n, 0, 4*math.Atan(math.Abs(bulge)), &a, &b, f)
}

// ellipse draws the points c + m·cos t + n·sin t, given in drawing units, for
// t from t0 on, a full turn at most.
func (p *plotter) ellipse(st *drawing.Style, c, m, n drawing.Point, t0, sweep float64) {
	if badPoint(c) || badPoint(m) || badPoint(n) || m == (drawing.Point{}) || !(sweep > 1e-12) || !p.start(st, 0) {
		return
	}
	c, m, n = p.at(c), p.vec(m), p.vec(n)
	half := drawing.Point{X: math.Hypot(m.X, n.X), Y: math.Hypot(m.Y, n.Y)}
	if p.measure == nil && !(rect{c.Sub(half), c.Add(half)}).meets(p.reach) {
		return
	}
	full := sweep >= 2*math.Pi-1e-9
	p.unit(func(f func(*seg) bool) {
		if !full {
			p.arc(c, m, n, t0, sweep, nil, nil, f)
			return
		}
		a := c.Add(m)
		p.arc(c, m, n, 0, 2*math.Pi, &a, &a, f)
	}, full)
	p.pen.lift(full)
}

// arc calls f with Bézier curves for the points c + m·cos t + n·sin t.
// first and last, if not nil, are the exact ends.
func (p *plotter) arc(c, m, n drawing.Point, t0, sweep float64, first, last *drawing.Point, f func(*seg) bool) {
	// One curve for a quarter is off by 0.00027 of the radius, and the
	// error falls with the sixth power of the angle.
	step, r := math.Pi/2, max(m.Len(), n.Len())
	if e := 0.02 / p.dev / (2.7e-4 * r); p.measure != nil {
		step *= 0.4
	} else if e < 1 {
		step *= math.Pow(e, 1.0/6)
	}
	k := int(min(max(math.Ceil(sweep/step-1e-9), 1), 1024))
	dt := sweep / float64(k)
	h := 4.0 / 3 * math.Tan(dt/4)
	point := func(t float64) (q, dir drawing.Point) {
		sin, cos := math.Sincos(t)
		return c.Add(m.Scale(cos)).Add(n.Scale(sin)), n.Scale(cos * h).Sub(m.Scale(sin * h))
	}
	a, da := point(t0)
	if first != nil {
		a = *first
	}
	for i := 1; i <= k; i++ {
		b, db := point(t0 + float64(i)*dt)
		if i == k && last != nil {
			b = *last
		}
		if !f(&seg{a, a.Add(da), b.Sub(db), b, true}) {
			return
		}
		a, da = b, db
	}
}

func goodSpline(e *drawing.Spline) bool {
	n, k := len(e.ControlPoints), e.Knots
	if e.Degree < 1 || e.Degree > maxDegree || n < e.Degree+1 || len(k) != n+e.Degree+1 {
		return false
	}
	for i, v := range k {
		if bad(v) || i > 0 && v < k[i-1] {
			return false
		}
	}
	for _, c := range e.ControlPoints {
		if badPoint(c) {
			return false
		}
	}
	return true
}

const maxDegree = 25

// spline calls f with Bézier curves for e. They are exact up to degree 3,
// and beyond it each span is divided into as many as the degree.
func (p *plotter) spline(e *drawing.Spline, f func(*seg) bool) {
	deg, knots := e.Degree, e.Knots
	parts := 1
	if deg > 3 {
		parts = deg
	}
	var prev drawing.Point
	drawn := false
	for k := deg; k < len(e.ControlPoints); k++ {
		if p.stop() {
			return
		}
		long := knots[k+1] - knots[k]
		if !(long > 0) {
			continue
		}
		// point returns the curve at u and how it moves in a third of a part.
		third := long / float64(parts) / 3
		point := func(u float64) (q, dir drawing.Point) {
			var w [maxDegree + 1]drawing.Point
			for i := 0; i <= deg; i++ {
				w[i] = p.at(e.ControlPoints[k-deg+i])
			}
			for r := 1; r <= deg; r++ {
				if r == deg {
					dir = w[deg].Sub(w[deg-1]).Scale(float64(deg) * third / long)
				}
				for i := deg; i >= r; i-- {
					lo, hi := knots[k-deg+i], knots[k+1+i-r]
					w[i] = w[i-1].Lerp(w[i], (u-lo)/(hi-lo))
				}
			}
			return w[deg], dir
		}
		a, da := point(knots[k])
		if drawn && a.Dist(prev)*p.dev < 1e-3 {
			a = prev // the same but for rounding
		}
		for i := 1; i <= parts; i++ {
			b, db := point(knots[k] + long*float64(i)/float64(parts))
			if badPoint(a) || badPoint(da) || badPoint(b) || badPoint(db) {
				return
			}
			if !f(&seg{a, a.Add(da), b.Sub(db), b, true}) {
				return
			}
			a, da = b, db
		}
		prev, drawn = a, true
	}
}

// unit draws one line or curve, that gen gives in pieces, solid or with one
// run of its dashes. gen is called twice for dashes.
func (p *plotter) unit(gen func(func(*seg) bool), closed bool) {
	if p.measure == nil && p.look.lt != nil && p.dashed < maxDashes {
		length := 0.0
		gen(func(s *seg) bool {
			length += s.length(nil)
			return !p.stop()
		})
		if fitDashes(&p.fit, p.look.lt, p.scale, length, 3/p.dev, closed) {
			from := 0.0
			gen(func(s *seg) bool {
				from = p.dash(s, from)
				return !p.stop()
			})
			return
		}
	}
	gen(func(s *seg) bool {
		p.solid(s)
		return !p.stop()
	})
}

// solid draws a piece of a line as it is.
func (p *plotter) solid(s *seg) {
	if p.measure != nil {
		if r := s.tight(); !badPoint(r.min) && !badPoint(r.max) {
			r = r.grow(p.pen.brush.width / 2)
			p.measure.add(r.min)
			p.measure.add(r.max)
		}
		return
	}
	box := s.box()
	switch {
	case !box.meets(p.reach):
	case box.within(p.room):
		p.pen.seg(s)
	case !s.curve:
		if t0, t1, ok := s.clip(p.reach); ok {
			p.pen.seg(&seg{a: s.at(t0), d: s.at(t1)})
		}
	default:
		p.halve(s, p.room, 0, 1, 0, func(t *seg, _, _ float64) { p.pen.seg(t) })
	}
}

// halve calls f with the parts of a large curve that can be seen, each within
// room, and the part of s that they are.
func (p *plotter) halve(s *seg, room rect, t0, t1 float64, depth int, f func(t *seg, t0, t1 float64)) {
	box := s.box()
	if !box.meets(p.reach) {
		return
	}
	if box.within(room) || depth > 60 {
		if depth <= 60 {
			f(s, t0, t1)
		}
		return
	}
	a, b := s.split(0.5)
	mid := (t0 + t1) / 2
	p.halve(&a, room, t0, mid, depth+1, f)
	p.halve(&b, room, mid, t1, depth+1, f)
}

// dash draws the dashes of a piece that starts at from along its line, and
// returns where it ends.
func (p *plotter) dash(s *seg, from float64) float64 {
	if !s.curve {
		long := s.length(nil)
		if t0, t1, ok := s.clip(p.reach); ok && long > 0 {
			p.dashPart(s, from, from+t0*long, from+t1*long, func(v float64) float64 { return (v - from) / long })
		}
		return from + long
	}
	var tab lengths
	long := s.length(&tab)
	if long > 0 {
		// Smaller parts than for a solid line, not to go through dashes that
		// can't be seen.
		w, h := p.reach.size()
		p.halve(s, p.reach.grow(max(w, h)/4), 0, 1, 0, func(_ *seg, t0, t1 float64) {
			p.dashPart(s, from, from+tab.to(t0), from+tab.to(t1), func(v float64) float64 { return tab.at(v - from) })
		})
	}
	return from + long
}

// dashPart draws the dashes between the lengths a and b, which are on s. t
// returns the parameter of s at a length.
func (p *plotter) dashPart(s *seg, from, a, b float64, t func(float64) float64) {
	p.fit.each(a, b, func(x, y float64) bool {
		p.dashed++
		if y-x < p.minWidth { // a dot; one on the joint of two pieces belongs to the second
			mid := (x + y) / 2
			if mid < a || mid >= b && (mid < p.fit.length || b < p.fit.length) {
				return true
			}
			u := t(mid)
			p.dot(s.at(u), s.dir(u), p.pen.brush.width)
			return !p.stop()
		}
		x, y = max(x, a), min(y, b)
		if x < y {
			c := s.part(t(x), t(y))
			p.pen.seg(&c)
		}
		return !p.stop()
	})
}

// dot draws a dot as long as the line is wide.
func (p *plotter) dot(at, dir drawing.Point, width float64) {
	if !(rect{at, at}).meets(p.reach) {
		return
	}
	if p.pen.brush.round {
		width *= 0.02 // its caps make the rest
	}
	n := dir.Len()
	if !(n > 0) || bad(n) {
		dir, n = drawing.Point{X: 1}, 1
	}
	d := dir.Scale(width / 2 / n)
	p.pen.lift(false)
	p.pen.seg(&seg{a: at.Sub(d), d: at.Add(d)})
	p.pen.lift(false)
}

func (p *plotter) hatch(e *drawing.Hatch) {
	k, ok := p.st.look(&e.Style)
	if !ok {
		return
	}
	for _, l := range e.Loops {
		for _, v := range l {
			if badPoint(v.P) {
				return
			}
		}
	}
	if p.measure == nil {
		p.pen.flush() // a hatch over another must not cut a hole in it
		p.pen.set(brush{fill: true, rule: gfx.EvenOdd, color: k.color})
		p.bounds(0)
	}
	for _, l := range e.Loops {
		if len(l) < 2 || len(l) == 2 && !(math.Abs(l[0].Bulge) > 0) && !(math.Abs(l[1].Bulge) > 0) {
			continue
		}
		p.loop(func(f func(*seg) bool) {
			ok := true
			g := func(s *seg) bool { ok = f(s) && !p.stop(); return ok }
			for i := 0; i < len(l) && ok; i++ {
				a, b := p.at(l[i].P), p.at(l[(i+1)%len(l)].P)
				if p.straight(a, b, l[i].Bulge) {
					g(&seg{a: a, d: b})
				} else if a != b {
					p.bulge(a, b, l[i].Bulge, g)
				}
			}
		})
	}
	p.pen.flush()
}

// loop adds a closed outline to what the pen fills. gen is called twice.
func (p *plotter) loop(gen func(func(*seg) bool)) {
	box := none
	if p.measure != nil {
		gen(func(s *seg) bool {
			t := s.tight()
			box.add(t.min)
			box.add(t.max)
			return true
		})
		if !box.empty() && !badPoint(box.min) && !badPoint(box.max) {
			p.measure.add(box.min)
			p.measure.add(box.max)
		}
		return
	}
	gen(func(s *seg) bool {
		b := s.box()
		box.add(b.min)
		box.add(b.max)
		return true
	})
	if p.err != nil || !box.meets(p.reach) {
		return
	}
	if box.within(p.room) {
		gen(func(s *seg) bool { p.pen.seg(s); return true })
		p.pen.lift(true)
		return
	}
	// Too large to give to the canvas: cut it to the view.
	p.pts = p.pts[:0]
	gen(func(s *seg) bool { p.flatten(s, 0); return true })
	pts := cut(p.pts, &p.pts2, p.reach)
	for i := range pts {
		if i > 0 {
			p.pen.seg(&seg{a: pts[i-1], d: pts[i]})
		}
	}
	p.pen.lift(true)
}

// flatten appends the ends of lines that follow s, coarse where s can't be
// seen.
func (p *plotter) flatten(s *seg, depth int) {
	if s.curve && depth < 60 && s.box().meets(p.reach) {
		bend := max(s.a.Sub(s.b).Add(s.c.Sub(s.b)).Len(), s.b.Sub(s.c).Add(s.d.Sub(s.c)).Len())
		if bend*p.dev > 0.1 {
			a, b := s.split(0.5)
			p.flatten(&a, depth+1)
			p.flatten(&b, depth+1)
			return
		}
	}
	p.pts = append(p.pts, s.d)
}

// brush is how the pen paints.
type brush struct {
	fill  bool
	rule  gfx.FillRule
	color gfx.Color
	width float64
	round bool
}

// pen collects neighbouring entities of one look into one path, as painting
// one is much faster than painting many.
type pen struct {
	c     target
	brush brush
	path  gfx.Path
	n     int // pieces in path

	down        bool // in the middle of a line
	broken      bool // the line has a gap
	first, last drawing.Point
	start       seg // the first piece of the line
	pieces      int // of the line
}

// set changes the brush between entities.
func (p *pen) set(b brush) {
	if b != p.brush || p.n > 2048 {
		p.flush()
		p.brush = b
	}
}

// seg draws a piece, joined to the last if it starts where that ended.
func (p *pen) seg(s *seg) {
	if !p.down || p.last != s.a {
		if p.down {
			p.broken = true
		} else {
			p.first, p.broken, p.pieces, p.start = s.a, false, 0, *s
		}
		p.path.MoveTo(s.a.X, s.a.Y)
		p.down = true
	}
	if s.curve {
		p.path.CubicTo(s.b.X, s.b.Y, s.c.X, s.c.Y, s.d.X, s.d.Y)
	} else {
		p.path.LineTo(s.d.X, s.d.Y)
	}
	p.last = s.d
	p.n++
	p.pieces++
}

// lift ends a line, joining its ends if it is closed and they are there.
func (p *pen) lift(closed bool) {
	switch {
	case !p.down || !closed:
	case p.brush.fill:
		p.path.Close()
	case p.last != p.first || p.pieces < 2:
	case !p.broken:
		p.path.Close()
	default:
		// Parts in between are out of the view, so there is no way round. The
		// first piece once more makes the corner.
		s := p.start
		p.seg(&s)
	}
	p.down = false
}

// flush paints what was collected.
func (p *pen) flush() {
	if p.n == 0 {
		return
	}
	p.path.Rule = p.brush.rule
	if p.brush.fill {
		p.c.Fill(&p.path, p.brush.color)
	} else {
		st := gfx.StrokeStyle{Width: p.brush.width}
		if p.brush.round {
			st.Join, st.Cap = gfx.RoundJoin, gfx.RoundCap
		}
		p.c.Stroke(&p.path, st, p.brush.color)
	}
	p.path.Reset()
	p.n = 0
	if p.down { // in the middle of a long line
		p.path.MoveTo(p.last.X, p.last.Y)
		p.broken = true
	}
}
