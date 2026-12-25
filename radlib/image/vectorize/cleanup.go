package vectorize

import (
	"math"
	"slices"
	"sort"
)

// mergeBudget is how many comparisons mergeArcs, mendNicks and mergeCollinear may
// make in one Trace, together: four times maxShapes squared, enough for about
// eight full passes (each pass compares every pair once, about maxShapes
// squared over two) over the most shapes Trace accepts. Merging repeats until
// nothing changes, so without a bound some drawings (thousands of arcs that
// join one by one) took minutes. Shapes left unjoined when it runs out are a
// quality gap, not an error.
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
	lines = mendNicks(lines, sw, tol, &budget)
	lines = closeJoints(lines, sw, reach)
	// A line that shrank to a point has no direction to merge by.
	lines = slices.DeleteFunc(lines, func(l Shape) bool { return l.Length() < 0.01 })
	lines = mergeCollinear(lines, sw, tol, &budget)
	// Drop small free-standing pieces.
	all := append(lines, other...)
	ix := newTouchIndex(all, reach)
	var out []Shape
	for i, s := range all {
		// Closing joints can pull both ends of a short piece between
		// two close junctions (where 1 px strokes cross) onto one point.
		if s.Kind == Line && s.Length() < 0.5 {
			continue
		}
		if s.Kind == Line && s.Length() < o.MinLength {
			if !ix.touches(s.P0, all, i, reach) && !ix.touches(s.P1, all, i, reach) {
				continue
			}
		}
		out = append(out, s)
	}
	return append(out, dots...)
}

// touches reports whether p lies on or near any shape other than skip.
func touches(p Point, all []Shape, skip int, reach float64) bool {
	for j := range all {
		if j != skip && touchesShape(p, &all[j], reach) {
			return true
		}
	}
	return false
}

// touchesShape reports whether p lies within reach of s. Arcs count as
// their whole circle.
func touchesShape(p Point, s *Shape, reach float64) bool {
	switch s.Kind {
	case Line:
		return segDist(p, s.P0, s.P1) <= reach
	case Arc, Circle, Dot:
		return math.Abs(dist(p, s.Center)-s.Radius) <= reach || s.Kind == Dot && dist(p, s.Center) <= s.Radius+reach
	}
	return false
}

// touchIndex answers touches through a grid, so checking every end of
// every shape is not quadratic in the number of shapes. Each shape is
// entered in the cells that come within pad of it, found by walking the
// grid columns along the shape, so a long diagonal or a large ring enters
// only the cells near it, not its bounding box. A shape that would enter
// more than touchIndexMaxCells cells, or has non-finite or huge
// coordinates, is checked for every point instead.
type touchIndex struct {
	cell   float64
	cells  map[[2]int32][]int32
	global []int32
}

const touchIndexMaxCells = 4096

// newTouchIndex indexes all for queries with a reach of at most pad,
// minus however far the shapes move (along themselves) after indexing.
func newTouchIndex(all []Shape, pad float64) *touchIndex {
	ix := &touchIndex{cell: max(16, 4*pad), cells: map[[2]int32][]int32{}}
	var keys [][2]int32
	for j := range all {
		var ok bool
		keys, ok = ix.cover(keys[:0], &all[j], pad)
		if !ok {
			ix.global = append(ix.global, int32(j))
			continue
		}
		for _, k := range keys {
			ix.cells[k] = append(ix.cells[k], int32(j))
		}
	}
	return ix
}

// cover appends to keys every cell whose centre lies within pad plus
// half a cell diagonal of s (Arcs count as their whole circle), so that
// every point within pad of s lies in one of them. It reports false
// when s has non-finite or huge coordinates or would enter more than
// touchIndexMaxCells cells. Shapes of other kinds enter no cells.
func (ix *touchIndex) cover(keys [][2]int32, s *Shape, pad float64) ([][2]int32, bool) {
	r := pad + ix.cell*math.Sqrt2/2 // centre to corner of a cell
	var x0, y0, x1, y1 float64
	switch s.Kind {
	case Line:
		x0, x1 = math.Min(s.P0.X, s.P1.X)-r, math.Max(s.P0.X, s.P1.X)+r
		y0, y1 = math.Min(s.P0.Y, s.P1.Y)-r, math.Max(s.P0.Y, s.P1.Y)+r
	case Arc, Circle, Dot:
		ro := s.Radius + r
		x0, x1, y0, y1 = s.Center.X-ro, s.Center.X+ro, s.Center.Y-ro, s.Center.Y+ro
	default:
		return keys, true
	}
	cx0, cy0, ok0 := ix.key(Point{x0, y0})
	cx1, cy1, ok1 := ix.key(Point{x1, y1})
	if !ok0 || !ok1 {
		return keys, false
	}
	// near reports whether the centre c is within r of s.
	near := func(c Point) bool {
		if s.Kind == Line {
			return segDist(c, s.P0, s.P1) <= r
		}
		d := dist(c, s.Center)
		return d <= s.Radius+r && (s.Kind == Dot || d >= s.Radius-r)
	}
	// Every candidate costs one test, entered or not; candidates per
	// column are at most a few more than the cells entered, so this
	// bound only trips for shapes that enter too many cells anyway.
	tested := 0
	// m widens the runs a little so that rounding in them never drops a
	// cell that near accepts; near decides.
	m := r*(1+1e-9) + 1e-9
	// span enters the cells of column cx whose centres have y in [lo, hi].
	span := func(cx int32, xc, lo, hi float64) bool {
		a := max(int64(math.Floor(lo/ix.cell-0.5)), int64(cy0))
		b := min(int64(math.Ceil(hi/ix.cell-0.5)), int64(cy1))
		for cy := a; cy <= b; cy++ {
			if tested++; tested > 4*touchIndexMaxCells {
				return false
			}
			if near(Point{xc, (float64(cy) + 0.5) * ix.cell}) {
				if len(keys) == touchIndexMaxCells {
					return false
				}
				keys = append(keys, [2]int32{cx, int32(cy)})
			}
		}
		return true
	}
	for cx := cx0; cx <= cx1; cx++ {
		if tested++; tested > 4*touchIndexMaxCells {
			return keys, false
		}
		xc := (float64(cx) + 0.5) * ix.cell
		if s.Kind == Line {
			// The part of the segment with x in [xc-r, xc+r]; a centre
			// in this column within r of the segment is within r of it
			// vertically.
			t0, t1 := 0.0, 1.0
			if dx := s.P1.X - s.P0.X; dx != 0 {
				ta, tb := (xc-m-s.P0.X)/dx, (xc+m-s.P0.X)/dx
				t0, t1 = max(t0, min(ta, tb)), min(t1, max(ta, tb))
			} else if math.Abs(xc-s.P0.X) > m {
				continue
			}
			if t0 > t1 {
				continue
			}
			ya := s.P0.Y + t0*(s.P1.Y-s.P0.Y)
			yb := s.P0.Y + t1*(s.P1.Y-s.P0.Y)
			if !span(cx, xc, math.Min(ya, yb)-m, math.Max(ya, yb)+m) {
				return keys, false
			}
			continue
		}
		// A ring: centres with distance in [Radius-r, Radius+r] from
		// the circle's centre, one or two runs in this column.
		dx := math.Abs(xc - s.Center.X)
		ro := s.Radius + m
		if dx > ro {
			continue
		}
		ho := math.Sqrt(ro*ro - dx*dx)
		ri := s.Radius - m
		if s.Kind == Dot || ri <= dx {
			if !span(cx, xc, s.Center.Y-ho, s.Center.Y+ho) {
				return keys, false
			}
			continue
		}
		hi := math.Sqrt(ri*ri - dx*dx)
		if !span(cx, xc, s.Center.Y-ho, s.Center.Y-hi) || !span(cx, xc, s.Center.Y+hi, s.Center.Y+ho) {
			return keys, false
		}
	}
	return keys, true
}

// key returns the cell holding p, or false for non-finite or huge p.
func (ix *touchIndex) key(p Point) (int32, int32, bool) {
	x, y := math.Floor(p.X/ix.cell), math.Floor(p.Y/ix.cell)
	if !(math.Abs(x) < 1<<30 && math.Abs(y) < 1<<30) {
		return 0, 0, false
	}
	return int32(x), int32(y), true
}

// touches is the package's touches over the indexed shapes; all must be
// the slice indexed, possibly with its shapes since moved along
// themselves by less than the pad left over beyond reach.
func (ix *touchIndex) touches(p Point, all []Shape, skip int, reach float64) bool {
	cx, cy, ok := ix.key(p)
	if !ok {
		return touches(p, all, skip, reach)
	}
	for _, list := range [2][]int32{ix.global, ix.cells[[2]int32{cx, cy}]} {
		for _, j := range list {
			if int(j) != skip && touchesShape(p, &all[j], reach) {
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
		ix := newTouchIndex(all, 0.75*sw)
		keep := lines[:0]
		for i, l := range lines {
			if l.Length() < 2.5*sw {
				a := ix.touches(l.P0, all, i, 0.75*sw)
				b := ix.touches(l.P1, all, i, 0.75*sw)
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
	const angTol = 1.5 * math.Pi / 180
	// The places in order of the lines in each of 119 parts of the
	// directions, which are wider than angTol, and of those in it and the
	// parts beside it: only these can be on one line with one in it. The
	// others still count against the budget.
	const parts = 119
	part := func(it *item) int { return min(int(it.dir*(parts/math.Pi)), parts-1) }
	var in, near [parts][]int32
	for at, i := range order {
		k := part(&items[i])
		in[k] = append(in[k], int32(at))
	}
	for changed := true; changed && *budget > 0; {
		changed = false
		for ai, i := range order {
			a := &items[i]
			if a.dead {
				continue
			}
			ux, uy := math.Cos(a.dir), math.Sin(a.dir)
			p := part(a)
			if near[p] == nil {
				near[p] = slices.Concat(in[(p+parts-1)%parts], in[p], in[(p+1)%parts])
				slices.Sort(near[p])
			}
			from, _ := slices.BinarySearch(near[p], int32(ai+1))
			most := int64(ai) + max(0, *budget) // the last place to look at
			*budget -= min(max(0, *budget), int64(len(order)-ai-1))
			for _, at := range near[p][from:] {
				if int64(at) > most {
					break
				}
				j := order[at]
				b := &items[j]
				if b.dead {
					continue
				}
				da := math.Abs(a.dir - b.dir)
				da = min(da, math.Pi-da)
				if da > angTol {
					continue
				}
				// express b in a's frame
				lb := &lines[j]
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

// mendNicks joins two lines on one line that a nick or a bump in the stroke
// keeps apart: thinning bends the centre line there, so that a few short lines
// lead from the one to the other. None of them is further than half a stroke
// from the line, inside its ink. Two lines that cross can share one.
// Each line end looked at spends one unit of budget; when it runs out the rest
// are left as they are.
func mendNicks(lines []Shape, sw, tol float64, budget *int64) []Shape {
	const most = 4 // short lines in a row
	short := 4 * sw
	type end struct {
		line int
		far  bool // P1
	}
	side := math.Max(1, sw)
	key := func(p Point) [2]int { return [2]int{int(math.Floor(p.X / side)), int(math.Floor(p.Y / side))} }
	ends := map[[2]int][]end{}
	at := func(e end) Point {
		if e.far {
			return lines[e.line].P1
		}
		return lines[e.line].P0
	}
	for i := range lines {
		for _, far := range []bool{false, true} {
			e := end{i, far}
			k := key(at(e))
			ends[k] = append(ends[k], e)
		}
	}
	dead := make([]bool, len(lines))
	for i := range lines {
		for _, far := range []bool{false, true} {
			if lines[i].Length() <= short {
				continue
			}
			a := lines[i]
			if !far {
				a.P0, a.P1 = a.P1, a.P0
			}
			n := a.Length()
			ux, uy := (a.P1.X-a.P0.X)/n, (a.P1.Y-a.P0.Y)/n
			// off is how far p lies from a's line, on how far along it.
			off := func(p Point) float64 { return math.Abs((p.X-a.P1.X)*uy - (p.Y-a.P1.Y)*ux) }
			on := func(p Point) float64 { return (p.X-a.P1.X)*ux + (p.Y-a.P1.Y)*uy }
			var chain [most]int
			links, from, p, last := 0, i, a.P1, -1
			for last < 0 && *budget > 0 {
				// the nearest line that starts here and stays on a's
				next, d := end{line: -1}, sw/2+1
				k := key(p)
				for y := k[1] - 1; y <= k[1]+1; y++ {
					for x := k[0] - 1; x <= k[0]+1; x++ {
						here := ends[[2]int{x, y}]
						*budget -= int64(len(here))
						for _, e := range here {
							o := at(end{e.line, !e.far})
							if e.line == from || on(o) <= on(p) || off(o) > sw/2 || off(at(e)) > sw/2 {
								continue
							}
							if q := dist(at(e), p); q < d || q == d && next.line >= 0 && e.line < next.line {
								next, d = e, q
							}
						}
					}
				}
				if next.line < 0 {
					break
				}
				b := &lines[next.line]
				if b.Length() > short {
					if links > 0 && off(b.P0) <= tol+0.5 && off(b.P1) <= tol+0.5 {
						last = next.line
					}
					break
				}
				if links == most {
					break
				}
				chain[links] = next.line
				links++
				from, p = next.line, at(end{next.line, !next.far})
			}
			if last < 0 {
				continue
			}
			for _, c := range chain[:links] {
				dead[c] = true
			}
			// Up to the other one; mergeCollinear makes them one line.
			b := &lines[last]
			e := b.P0
			if on(b.P1) < on(e) {
				e = b.P1
			}
			if t := on(e); t > 0 {
				q := Point{a.P1.X + t*ux, a.P1.Y + t*uy}
				if far {
					lines[i].P1 = q
				} else {
					lines[i].P0 = q
				}
			}
		}
	}
	keep := lines[:0]
	for i, l := range lines {
		if !dead[i] {
			keep = append(keep, l)
		}
	}
	return keep
}

// closeJoints moves each line end that stops near another line onto the
// intersection with it, closing corners and T-junctions exactly. Only a stub,
// no longer than the stroke is wide or than what thinning leaves between two
// close junctions, may shrink to a point that way.
//
// An end moves along its line by reach at most, so an index of the lines as
// they are at first finds what is near it.
func closeJoints(lines []Shape, sw, reach float64) []Shape {
	ix := newTouchIndex(lines, 2*reach+1)
	stub := math.Max(sw, 2.5)
	for i := range lines {
		for end := 0; end < 2; end++ {
			l := &lines[i]
			e, far := l.P0, l.P1
			if end == 1 {
				e, far = far, e
			}
			best, bestD, bestJ := Point{}, math.Inf(1), -1
			try := func(j int) {
				if j == i {
					return
				}
				m := &lines[j]
				if segDist(e, m.P0, m.P1) > reach+0.5 {
					return
				}
				p, ok := intersect(l.P0, l.P1, m.P0, m.P1)
				if !ok {
					return
				}
				d := dist(p, e)
				// the intersection must be near the end, and on m or
				// just past its end
				if d > reach || segDist(p, m.P0, m.P1) > reach {
					return
				}
				// nor nearer the other end, whose joint it is: the line
				// would shrink to that point
				if dist(p, far) < d && dist(e, far) > stub {
					return
				}
				// the first of the lines that are as near
				if d < bestD || d == bestD && j < bestJ {
					best, bestD, bestJ = p, d, j
				}
			}
			if cx, cy, ok := ix.key(e); ok {
				for _, list := range [2][]int32{ix.global, ix.cells[[2]int32{cx, cy}]} {
					for _, j := range list {
						try(int(j))
					}
				}
			} else {
				for j := range lines {
					try(j)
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
