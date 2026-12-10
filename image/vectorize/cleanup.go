package vectorize

import (
	"math"
	"sort"
)

// mergeBudget is how many pairwise comparisons mergeArcs and
// mergeCollinear may make in one Trace, together: four times
// maxShapes squared, enough for about eight full passes (each pass
// compares every pair once, about maxShapes squared over two) over the
// most shapes Trace accepts. Merging repeats until nothing changes, so without a
// bound some drawings (thousands of arcs that join one by one) took
// minutes. Shapes left unjoined when it runs out are a quality gap,
// not an error.
func mergeBudget(maxShapes int) int64 {
	n := float64(maxShapes)
	if b := 4 * n * n; b < math.MaxInt64/2 {
		return int64(b)
	}
	return math.MaxInt64 / 2
}

// cleanup straightens, joins and closes the fitted shapes.
func cleanup(shapes []Shape, dots []Shape, sw float64, o Options) []Shape {
	tol := o.Tolerance
	reach := 1.5*sw + tol
	var lines, other []Shape
	for _, s := range shapes {
		if s.Kind == Line {
			if dist(s.P0, s.P1) > 0.01 {
				lines = append(lines, s)
			}
		} else {
			other = append(other, s)
		}
	}
	// Drop everything inside a dot; it is the dot.
	if len(dots) > 0 {
		inDot := func(p Point) int {
			for i, d := range dots {
				if dist(p, d.Center) <= d.Radius+sw {
					return i
				}
			}
			return -1
		}
		keep := lines[:0]
		for _, l := range lines {
			a, b := inDot(l.P0), inDot(l.P1)
			if a >= 0 && a == b {
				continue
			}
			// extend or trim the end along the line to opposite the
			// dot's centre
			if a >= 0 {
				l.P0 = project(dots[a].Center, l.P0, l.P1)
			}
			if b >= 0 {
				l.P1 = project(dots[b].Center, l.P0, l.P1)
			}
			keep = append(keep, l)
		}
		lines = keep
		ko := other[:0]
		for _, s := range other {
			if s.Kind == Arc && inDot(s.P0) >= 0 && inDot(s.P1) >= 0 && s.Radius < 2*sw+tol {
				continue
			}
			ko = append(ko, s)
		}
		other = ko
	}
	snap := func() {
		if o.NoSnap {
			return
		}
		lim := math.Tan(o.SnapAngle * math.Pi / 180)
		for i := range lines {
			l := &lines[i]
			dx, dy := l.P1.X-l.P0.X, l.P1.Y-l.P0.Y
			switch {
			case math.Abs(dy) <= lim*math.Abs(dx):
				y := (l.P0.Y + l.P1.Y) / 2
				l.P0.Y, l.P1.Y = y, y
			case math.Abs(dx) <= lim*math.Abs(dy):
				x := (l.P0.X + l.P1.X) / 2
				l.P0.X, l.P1.X = x, x
			}
		}
	}
	budget := mergeBudget(o.MaxShapes)
	other = mergeArcs(other, tol, &budget)
	snap()
	lines = removeSpurs(lines, other, sw)
	lines = mergeCollinear(lines, sw, tol, &budget)
	snap()
	lines = closeJoints(lines, reach)
	lines = mergeCollinear(lines, sw, tol, &budget)
	// Drop small free-standing pieces.
	all := append(lines, other...)
	var out []Shape
	for i, s := range all {
		if s.Kind == Line && s.Length() < o.MinLength {
			if !touches(s.P0, all, i, reach) && !touches(s.P1, all, i, reach) {
				continue
			}
		}
		out = append(out, s)
	}
	return append(out, dots...)
}

// touches reports whether p lies on or near any shape other than skip.
func touches(p Point, all []Shape, skip int, reach float64) bool {
	for j, s := range all {
		if j == skip {
			continue
		}
		switch s.Kind {
		case Line:
			if segDist(p, s.P0, s.P1) <= reach {
				return true
			}
		case Arc, Circle, Dot:
			if math.Abs(dist(p, s.Center)-s.Radius) <= reach || s.Kind == Dot && dist(p, s.Center) <= s.Radius+reach {
				return true
			}
		}
	}
	return false
}

// removeSpurs drops short lines that hang off something at one end and
// touch nothing at the other: thinning leaves them at corners and
// bumps.
func removeSpurs(lines, other []Shape, sw float64) []Shape {
	for pass := 0; pass < 2; pass++ {
		all := append(append([]Shape(nil), lines...), other...)
		keep := lines[:0]
		for i, l := range lines {
			if l.Length() < 2.5*sw {
				a := touches(l.P0, all, i, 0.75*sw)
				b := touches(l.P1, all, i, 0.75*sw)
				if a != b {
					continue
				}
			}
			keep = append(keep, l)
		}
		lines = keep
	}
	return lines
}

// mergeCollinear joins lines that lie on one line and touch, overlap or
// leave a gap of at most twice the stroke width. Each comparison of two
// lines spends one unit of budget; when it runs out the lines not yet
// joined are left as they are.
func mergeCollinear(lines []Shape, sw, tol float64, budget *int64) []Shape {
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

// closeJoints moves each line end that stops near another line onto the
// intersection with it, closing corners and T-junctions exactly.
func closeJoints(lines []Shape, reach float64) []Shape {
	for i := range lines {
		for end := 0; end < 2; end++ {
			l := &lines[i]
			e := l.P0
			if end == 1 {
				e = l.P1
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

// project returns the foot of the perpendicular from p to line a-b.
func project(p, a, b Point) Point {
	dx, dy := b.X-a.X, b.Y-a.Y
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return a
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / l2
	return Point{a.X + t*dx, a.Y + t*dy}
}

// mergeArcs joins arcs of one circle that meet end to end, and turns
// arcs that close into full circles. Each comparison of two arcs spends
// one unit of budget; when it runs out the arcs not yet joined are left
// as they are.
func mergeArcs(sh []Shape, tol float64, budget *int64) []Shape {
	dead := make([]bool, len(sh))
	for changed := true; changed; {
		changed = false
		for i := 0; i < len(sh); i++ {
			if dead[i] || sh[i].Kind != Arc {
				continue
			}
			for j := i + 1; j < len(sh); j++ {
				if *budget <= 0 {
					return compact(sh, dead)
				}
				*budget--
				if dead[j] {
					continue
				}
				a, b := &sh[i], &sh[j]
				if b.Kind != Arc || dist(a.Center, b.Center) > 2*tol || math.Abs(a.Radius-b.Radius) > 1.5*tol {
					continue
				}
				// both arcs as [start, end] intervals; join if they touch
				r := (a.Radius*(a.End-a.Start) + b.Radius*(b.End-b.Start)) / ((a.End - a.Start) + (b.End - b.Start))
				c := Point{(a.Center.X + b.Center.X) / 2, (a.Center.Y + b.Center.Y) / 2}
				gapTol := 2*tol/r + 0.15
				bs, be := b.Start, b.End
				for bs < a.Start-math.Pi {
					bs += 2 * math.Pi
					be += 2 * math.Pi
				}
				for bs > a.Start+math.Pi {
					bs -= 2 * math.Pi
					be -= 2 * math.Pi
				}
				var lo, hi float64
				switch {
				case math.Abs(bs-a.End) < gapTol:
					lo, hi = a.Start, be
				case math.Abs(a.Start-be) < gapTol:
					lo, hi = bs, a.End
				case math.Abs(bs+2*math.Pi-a.End) < gapTol:
					lo, hi = a.Start, be+2*math.Pi
				case math.Abs(a.Start-(be-2*math.Pi)) < gapTol:
					lo, hi = bs-2*math.Pi, a.End
				default:
					continue
				}
				var m Shape
				if hi-lo >= 2*math.Pi-2*gapTol {
					m = Shape{Kind: Circle, Center: c, Radius: r}
				} else {
					m = Shape{Kind: Arc, Center: c, Radius: r, Start: lo, End: hi,
						P0: Point{c.X + r*math.Cos(lo), c.Y + r*math.Sin(lo)},
						P1: Point{c.X + r*math.Cos(hi), c.Y + r*math.Sin(hi)}}
				}
				sh[i] = m
				dead[j] = true
				changed = true
				if m.Kind != Arc {
					break
				}
				// The grown arc may now meet arcs already passed over:
				// scan again from the start for this i.
				j = i
			}
		}
	}
	return compact(sh, dead)
}

// compact drops the shapes marked dead.
func compact(sh []Shape, dead []bool) []Shape {
	out := sh[:0]
	for i, s := range sh {
		if !dead[i] {
			out = append(out, s)
		}
	}
	return out
}
