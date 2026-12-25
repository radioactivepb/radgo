package render

import (
	"context"
	"fmt"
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

	dashed  int // dashes drawn so far
	letters int // of the text so far, see maxLetters
	faces   styleFaces
	found   map[*drawing.TextStyle]bool // the styles that spendStyle counted
	runes   map[rune]bool               // of the text so far, but ASCII
	ticks   int
	err     error // of ctx or the canvas
	maxWork int64 // see baseWork; what is done is in pen.work
	splines int64 // work of the splines measured so far
	barred  int   // texts drawn as bars because of maxLetters
	pts     []drawing.Point
	pts2    []drawing.Point
}

func newPlotter(ctx context.Context, d *drawing.Drawing, o *Options) *plotter {
	p := &plotter{ctx: ctx, d: d, o: o, st: newStyles(d, o), found: map[*drawing.TextStyle]bool{}, maxWork: math.MaxInt64}
	p.pen.end = p.check
	return p
}

// check reports whether ctx has ended or the canvas has failed. It is called
// before all that can take long.
func (p *plotter) check() bool {
	if p.err == nil {
		p.err = p.ctx.Err()
	}
	if w, ok := p.pen.c.(*svgWriter); ok && p.err == nil {
		p.err = w.err
	}
	return p.err != nil
}

// stop is check for each small piece of work. It also reports that the work
// allowed for one drawing is used up.
func (p *plotter) stop() bool {
	if p.ticks++; p.ticks&1023 == 0 {
		p.check()
	}
	return p.err != nil || p.full()
}

// full reports whether more was done than maxWork allows.
func (p *plotter) full() bool { return p.pen.work > p.maxWork }

// all goes through the entities.
func (p *plotter) all() error {
	for i, e := range p.d.Entities {
		if i == 0 && p.check() || p.stop() {
			break
		}
		p.entity(e)
	}
	p.pen.flush()
	p.check()
	switch {
	case p.err != nil:
		return p.err
	case p.full():
		return fmt.Errorf("%w: it takes too much work to paint, so it is drawn only in part", ErrTooLarge)
	case p.barred > 0:
		return fmt.Errorf("%w: it has too much long text, so %d texts are drawn as grey bars", ErrTooLarge, p.barred)
	}
	return nil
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
				p.pen.lift()
				return
			}
			p.unit(func(f func(*seg) bool) { f(&seg{a: a, d: b}) }, false)
			p.pen.lift()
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
			p.pen.lift()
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
		b.width = max(p.minWidth, min(wide*p.scale, 1<<40))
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
	first, long, broken := pa, false, badA
	p.pen.loop = e.Closed
	for i := 1; i <= last; i++ {
		if p.stop() {
			return
		}
		b := e.Vertices[i%n]
		pb, badB := p.at(b.P), badPoint(b.P)
		long = long || pa != pb
		broken = broken || badB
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
	}
	if !long && !broken { // all in one place: a dot, as for a line
		if p.measure != nil {
			p.solid(&seg{a: first, d: first})
		} else {
			p.dot(first, drawing.Point{X: 1}, p.pen.brush.width)
		}
	}
	p.pen.lift()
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
	p.pen.loop = full
	p.unit(func(f func(*seg) bool) {
		if !full {
			p.arc(c, m, n, t0, sweep, nil, nil, f)
			return
		}
		a := c.Add(m)
		p.arc(c, m, n, 0, 2*math.Pi, &a, &a, f)
	}, full)
	p.pen.lift()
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
		p.pen.work += arcWork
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
	// Working out a point takes time with the square of the degree, which
	// counts as work.
	cost := int64((parts + 1) * deg * deg / 8)
	if p.measure != nil {
		p.splines += cost * int64(len(e.ControlPoints)-deg)
		if p.splines > baseWork {
			// The curve is inside its control points.
			for _, c := range e.ControlPoints {
				q := p.at(c)
				if !badPoint(q) {
					f(&seg{a: q, d: q})
				}
			}
			return
		}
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
		p.pen.work += cost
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
			if s.curve {
				p.pen.work += lengthWork
			}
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

// note takes r into what is measured, unless it is empty or reaches too far.
func (p *plotter) note(r rect) {
	if !r.empty() && !badPoint(r.min) && !badPoint(r.max) {
		p.measure.add(r.min)
		p.measure.add(r.max)
	}
}

// solid draws a piece of a line as it is.
func (p *plotter) solid(s *seg) {
	if p.measure != nil {
		p.note(s.tight().grow(p.pen.brush.width / 2))
		return
	}
	p.pen.work++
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
	p.pen.work++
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
	var tab lengths
	long := s.length(&tab)
	if !(long > 0) {
		return from
	}
	p.pen.work++
	if !s.curve {
		if t0, t1, ok := s.clip(p.reach); ok {
			p.dashPart(s, &tab, from, t0, t1)
		}
		return from + long
	}
	p.pen.work += lengthWork
	// Smaller parts than for a solid line, not to go through dashes that
	// can't be seen.
	w, h := p.reach.size()
	p.halve(s, p.reach.grow(max(w, h)/4), 0, 1, 0, func(_ *seg, t0, t1 float64) {
		p.dashPart(s, &tab, from, t0, t1)
	})
	return from + long
}

// dashPart draws the dashes of s, which starts at from along its line, from
// t0 to t1. tab has its lengths.
func (p *plotter) dashPart(s *seg, tab *lengths, from, t0, t1 float64) {
	if p.dashed >= maxDashes {
		c := s.part(t0, t1)
		p.pen.seg(&c)
		return
	}
	long := tab[len(tab)-1]
	// Lengths that differ by rounding only are the same, or a corner at the
	// end of s would be missed.
	tiny := 1e-9 * p.fit.length
	t := func(v float64) float64 {
		switch {
		case v <= tiny:
			return 0
		case v >= long-tiny:
			return 1
		}
		return tab.at(v)
	}
	a, b := tab.to(t0), tab.to(t1)
	atEnd := t1 == 1 && from+long >= p.fit.length-tiny
	p.fit.each(from+a, from+b, func(x, y float64) bool {
		x, y = x-from, y-from
		if p.dashed >= maxDashes { // the rest is solid
			if x = max(x, a); b-x > tiny {
				c := s.part(t(x), t1)
				p.pen.seg(&c)
			}
			return false
		}
		p.dashed++
		if y-x < p.minWidth { // a dot; one on the joint of two pieces belongs to the second
			mid := (x + y) / 2
			if mid >= a && (mid < b || atEnd) {
				size := p.minWidth
				if x == y {
					size = p.pen.brush.width
				}
				u := t(mid)
				p.dot(s.at(u), s.dir(u), size)
			}
			return !p.stop()
		}
		x, y = max(x, a), min(y, b)
		if y-x > tiny {
			c := s.part(t(x), t(y))
			p.pen.seg(&c)
		}
		return !p.stop()
	})
}

// dot draws a dot this long.
func (p *plotter) dot(at, dir drawing.Point, long float64) {
	if !(rect{at, at}).meets(p.reach) {
		return
	}
	if p.pen.brush.round {
		long *= 0.02 // its caps make the rest
	}
	n := dir.Len()
	if !(n > 0) || bad(n) {
		dir, n = drawing.Point{X: 1}, 1
	}
	d := dir.Scale(long / 2 / n)
	p.pen.seg(&seg{a: at.Sub(d), d: at.Add(d)})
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
	if p.full() {
		p.pen.drop() // it can lack a part of its outline, and would be another shape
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
		p.note(box)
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
	p.pen.fill(box)
	if box.within(p.room) {
		p.outline(gen)
		return
	}
	// Too large to give to the canvas: cut it to the view.
	p.pts = p.pts[:0]
	gen(func(s *seg) bool { p.flatten(s, 0); return true })
	pts := cut(p.pts, &p.pts2, p.reach)
	p.outline(func(f func(*seg) bool) {
		for i := range pts {
			if i > 0 {
				f(&seg{a: pts[i-1], d: pts[i]})
			}
		}
	})
}

// outline gives the pen a closed outline to fill.
func (p *plotter) outline(gen func(func(*seg) bool)) {
	p.pen.lift()
	p.pen.loop = true
	gen(func(s *seg) bool { p.pen.seg(s); return true })
	p.pen.lift()
}

// flatten appends the ends of lines that follow s, coarse where s can't be
// seen.
func (p *plotter) flatten(s *seg, depth int) {
	p.pen.work++
	if s.curve && depth < 60 && s.box().meets(p.reach) {
		bend := max(s.a.Sub(s.b).Add(s.c.Sub(s.b)).Len(), s.b.Sub(s.c).Add(s.d.Sub(s.c)).Len())
		if bend*p.dev > 0.1 {
			a, b := s.split(0.5)
			p.flatten(&a, depth+1)
			p.flatten(&b, depth+1)
			return
		}
	}
	// Of points beyond one side of the view only the first and the last
	// matter, and there can be very many.
	if n := len(p.pts); n >= 2 {
		x, y, z := p.pts[n-2], p.pts[n-1], s.d
		r := p.reach
		if max(x.X, y.X, z.X) < r.min.X || min(x.X, y.X, z.X) > r.max.X || max(x.Y, y.Y, z.Y) < r.min.Y || min(x.Y, y.Y, z.Y) > r.max.Y {
			p.pts[n-1] = z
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

// batch is how many pieces the pen collects before it paints.
const batch = 4096

// pen collects neighbouring entities of one look into one path, as painting
// one is much faster than painting many. It paints a long line in parts.
type pen struct {
	c     target
	end   func() bool // reports that nothing more is to be painted
	brush brush
	path  gfx.Path
	n     int // pieces in path

	loop bool // the next line, or this one, is closed
	down bool // in the middle of a line
	last drawing.Point

	// work is what was done so far: one for a piece, and one for each pixel
	// that it goes through the view. A filled shape counts a 32nd of the
	// pixels of its box, too, and a wide line those that it covers, and for
	// each piece its ends, which can be much longer than the piece. An SVG is
	// not painted, so there a piece counts eight and its pixels nothing.
	work int64
	view rect
	dev  float64 // pixels per canvas unit; 0 where nothing is painted
	each float64 // what a piece counts by itself

	broken bool // the line has a gap
	// head has the pieces of a closed line up to its first gap. They are
	// drawn last, after those that lead to them, so that the first corner is
	// like the others and nothing is drawn twice, which would make it bolder.
	head []seg
}

// set changes the brush between entities.
func (p *pen) set(b brush) {
	if b != p.brush || p.n >= batch/2 {
		p.flush()
		p.brush = b
	}
}

// seg draws a piece, joined to the last if it starts where that ended.
func (p *pen) seg(s *seg) {
	first := !p.down
	if first {
		p.down, p.broken, p.head = true, false, p.head[:0]
	}
	joined := !first && p.last == s.a
	if p.loop && !p.brush.fill && !p.broken {
		if first || joined && len(p.head) < batch {
			p.head = append(p.head, *s)
			p.last = s.d
			return
		}
		p.broken = true
		if joined { // too long to keep: only half of a piece is
			a, b := p.head[0].split(0.5)
			p.path.MoveTo(b.a.X, b.a.Y)
			p.add(&b)
			for i := range p.head[1:] {
				p.add(&p.head[1+i])
			}
			p.head = append(p.head[:0], a)
		}
	}
	if p.n >= batch && !p.brush.fill {
		if joined { // not at the corner, which would be lost
			a, b := s.split(0.5)
			p.add(&a)
			p.flush()
			p.path.MoveTo(b.a.X, b.a.Y)
			p.add(&b)
			return
		}
		p.flush()
	}
	if !joined {
		p.path.MoveTo(s.a.X, s.a.Y)
	}
	p.add(s)
}

// seen returns the size of the part of r that is in the view, or no further
// from it than pad, but no more than the size of the view.
func (p *pen) seen(r rect, pad float64) (w, h float64) {
	v := p.view.grow(pad)
	w = max(min(r.max.X, v.max.X)-max(r.min.X, v.min.X), 0)
	h = max(min(r.max.Y, v.max.Y)-max(r.min.Y, v.min.Y), 0)
	vw, vh := p.view.size()
	return min(w, vw) * p.dev, min(h, vh) * p.dev
}

// count adds n to the work.
func (p *pen) count(n float64) {
	if n > 0 { // not NaN
		p.work += int64(min(n, 1<<32))
	}
}

// fill counts the inside of a shape in the box r.
func (p *pen) fill(r rect) {
	w, h := p.seen(r, 0)
	p.count(w * h / 32)
}

// add appends s to the path, which is where s starts.
func (p *pen) add(s *seg) {
	pad, ends := 0.0, 0.0
	if !p.brush.fill {
		pad = p.brush.width / 2
	}
	w, h := p.seen(s.box(), pad)
	long := w + h
	if !p.brush.fill { // a wide line is filled, but no wider than the view
		vw, vh := p.seen(p.view, 0)
		wide := min(p.brush.width*p.dev, vw+vh)
		long *= 1 + wide/32
		// The ends of a piece and the corner to the next one, or the
		// circles around them. For a thin line they are a part of the piece.
		if ends = 3 * max(wide-2, 0); p.brush.round {
			ends *= 2
		}
	}
	p.count(p.each + long + ends)
	if s.curve {
		p.path.CubicTo(s.b.X, s.b.Y, s.c.X, s.c.Y, s.d.X, s.d.Y)
	} else {
		p.path.LineTo(s.d.X, s.d.Y)
	}
	p.last = s.d
	p.n++
}

// lift ends a line.
func (p *pen) lift() {
	switch {
	case !p.down || !p.loop:
	case p.brush.fill:
		p.path.Close()
	case p.broken:
		for i := range p.head {
			p.seg(&p.head[i])
		}
	default:
		start := p.head[0].a
		p.path.MoveTo(start.X, start.Y)
		for i := range p.head {
			p.add(&p.head[i])
		}
		if p.last == start && len(p.head) > 1 {
			p.path.Close()
		}
	}
	p.down, p.loop = false, false
}

// drop forgets what was collected.
func (p *pen) drop() {
	p.path.Reset()
	p.n = 0
}

// flush paints what was collected.
func (p *pen) flush() {
	if p.n == 0 {
		return
	}
	if !p.end() {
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
	}
	p.drop()
}
