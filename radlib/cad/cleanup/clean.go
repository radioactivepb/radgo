package cleanup

import (
	"cmp"
	"math"
	"slices"
	"sort"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// span is a line of MergeCollinear: one of the pieces it was given, or one
// that it made of several.
type span struct {
	p0, p1 drawing.Point
	piece  int // of the pieces given, or -1
	style  int // number of the style, or -1 for a line that is not compared
}

// lineRec is one span with its direction bucket, angle, offset and
// parameter range along the line, as MergeCollinear sorts and groups them.
type lineRec struct {
	bucket   int64
	ang, off float64
	t0, t1   float64
	span     int
}

// MergeCollinear merges line pieces of the same style that lie on the same
// infinite line and overlap or touch (within tol) into single lines. This
// removes duplicated strokes and re-unites lines that the PDF producer split
// into many short segments.
//
// The direction a piece was drawn in does not matter, and lines near the x
// axis merge across the 0/π direction seam. Pieces are grouped by direction
// in buckets of about 1e-5 rad; two pieces whose directions differ by more
// than about half a bucket (5 µrad) may not be merged; for pieces traced
// from a scan, whose directions differ by far more, use
// [MergeNearCollinear]. A NaN, negative or
// infinite tol is treated as 0. Pieces with NaN or infinite coordinates are
// returned unchanged. Pieces no longer than tol/100, including zero-length
// ones, are dropped. The output is deterministic: the same input always gives
// the same output. Reordering the input can change which near-parallel
// pieces merge, because each piece is compared with the first piece of its
// group.
//
// tol is a distance in drawing units: both ends of one line must be within
// tol of the other's line, and the gap between them along it at most tol.
// Kind is not checked: every piece is treated as the line from P0 to P1,
// so pass only [KindLine] pieces. Pieces whose coordinates overflow when
// projected are also returned unchanged; the unchanged pieces come first
// in the output, then the rest grouped by style in order of first
// appearance and sorted by direction and offset, not in input order.
//
// The result is a new slice; lines is not modified. A piece that merges
// with nothing is returned as it was. A merged line is a new [KindLine]
// piece with only P0, P1 and the style set, recomputed on the first
// piece's carrier (so they may differ from the input in the last bits),
// and its direction may be reversed.
func MergeCollinear(lines []Piece, tol float64) []Piece {
	if !(tol >= 0) || math.IsInf(tol, 0) {
		tol = 0 // NaN, negative or infinite
	}
	// The pieces are large, so what is sorted and merged is small records
	// that point to them.
	m := collinear{tol: tol}
	numbers := map[drawing.Style]int{}
	spans := make([]span, 0, len(lines))
	for i := range lines {
		p := &lines[i]
		if p.P1.Dist(p.P0) <= tol*0.01 {
			continue // degenerate, including a zero-length line at tol 0
		}
		st := -1
		// Not comparable: NaN offsets would defeat the sorted scan and make
		// it quadratic.
		if finite(p.P0.X, p.P0.Y, p.P1.X, p.P1.Y) {
			ok := false
			if st, ok = numbers[p.Style]; !ok {
				st = len(m.styles)
				numbers[p.Style] = st
				m.styles = append(m.styles, p.Style)
			}
		}
		spans = append(spans, span{p.P0, p.P1, i, st})
	}
	// Lines are compared only within one bucket of direction, so two
	// lines whose directions straddle a bucket edge are not merged. A
	// second pass with the edges moved half a bucket merges the pairs
	// the first one split (the ones less than half a bucket apart).
	spans = m.merge(m.merge(spans, 0.5), 0)
	if len(spans) == 0 {
		return nil
	}
	out := make([]Piece, len(spans))
	for i, s := range spans {
		if s.piece >= 0 {
			out[i] = lines[s.piece] // keep exact original coordinates
		} else {
			out[i] = Piece{Kind: KindLine, P0: s.p0, P1: s.p1, Style: m.styles[s.style]}
		}
	}
	return out
}

// angleBuckets is the number of buckets of line directions in a half
// turn, each about 1e-5 radians wide. The buckets wrap: the last one is
// next to the first, as a direction just under π is next to 0.
const angleBuckets = 314159

// angleBucket is the width in radians of a bucket of line directions.
const angleBucket = math.Pi / angleBuckets

// collinear is the work of one MergeCollinear.
type collinear struct {
	tol    float64
	styles []drawing.Style // by number, in the order of their first line

	recs, cl []lineRec // kept from pass to pass
	used     []bool
	spare    []span
}

// merge merges the spans whose directions are in one bucket. The buckets are
// moved by shift of one. It keeps spans
// to reuse, so they are not valid afterwards.
func (m *collinear) merge(spans []span, shift float64) []span {
	tol := m.tol
	out := slices.Grow(m.spare[:0], len(spans))
	recs := slices.Grow(m.recs[:0], len(spans))
	for i := range spans {
		s := &spans[i]
		d := s.p1.Sub(s.p0)
		if s.style < 0 {
			out = append(out, *s)
			continue
		}
		if d.Len() <= tol*0.01 {
			continue
		}
		// The direction as an angle in [0, π), so a line drawn the other
		// way gets the same one. Its bucket wraps: a direction just under
		// π that falls in bucket angleBuckets is in bucket 0, as -ε, next
		// to the directions just over 0. Every bucket edge, 0 included,
		// is then one of the edges the second pass moves.
		ang := math.Atan2(d.Y, d.X)
		if ang < 0 {
			ang += math.Pi
		}
		if ang >= math.Pi {
			ang -= math.Pi
		}
		bucket := int64(math.Floor(ang/angleBucket + shift))
		if bucket >= angleBuckets {
			bucket -= angleBuckets
			ang -= math.Pi
		}
		dir := drawing.Point{X: math.Cos(ang), Y: math.Sin(ang)}
		n := drawing.Point{X: -dir.Y, Y: dir.X}
		off := n.Dot(s.p0)
		t0, t1 := dir.Dot(s.p0), dir.Dot(s.p1)
		if !finite(off, t0, t1) {
			out = append(out, *s) // coordinates so large that the sums overflow
			continue
		}
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		recs = append(recs, lineRec{bucket, ang, off, t0, t1, i})
	}
	slices.SortFunc(recs, func(a, b lineRec) int {
		if c := cmp.Compare(spans[a.span].style, spans[b.span].style); c != 0 {
			return c
		}
		if c := cmp.Compare(a.bucket, b.bucket); c != 0 {
			return c
		}
		if c := cmp.Compare(a.off, b.off); c != 0 {
			return c
		}
		return cmp.Compare(a.span, b.span)
	})
	used := slices.Grow(m.used[:0], len(recs))[:len(recs)]
	clear(used)
	cl := m.cl
	for i := range recs {
		if used[i] {
			continue
		}
		// collect a cluster of lines on the same carrier line
		first := &recs[i]
		style := spans[first.span].style
		cl = append(cl[:0], *first)
		for j := i + 1; j < len(recs); j++ {
			if used[j] {
				continue
			}
			r := &recs[j]
			if r.bucket != first.bucket || r.off-first.off > tol || spans[r.span].style != style {
				break
			}
			if !sameCarrier(first, &spans[r.span], tol) {
				continue
			}
			cl = append(cl, *r)
			used[j] = true
		}
		// merge intervals along the carrier
		slices.SortStableFunc(cl, func(a, b lineRec) int { return cmp.Compare(a.t0, b.t0) })
		dir := drawing.Point{X: math.Cos(cl[0].ang), Y: math.Sin(cl[0].ang)}
		foot := drawing.Point{X: -dir.Y, Y: dir.X}.Scale(cl[0].off)
		for k := 0; k < len(cl); {
			from, end := k, cl[k].t1
			for k++; k < len(cl) && cl[k].t0 <= end+tol; k++ {
				end = math.Max(end, cl[k].t1)
			}
			if k == from+1 {
				out = append(out, spans[cl[from].span])
			} else {
				out = append(out, span{dir.Scale(cl[from].t0).Add(foot), dir.Scale(end).Add(foot), -1, style})
			}
		}
	}
	m.recs, m.cl, m.used, m.spare = recs, cl, used, spans
	return out
}

func sameCarrier(a *lineRec, b *span, tol float64) bool {
	// distance of b's end points from a's carrier line
	dir := drawing.Point{X: math.Cos(a.ang), Y: math.Sin(a.ang)}
	n := drawing.Point{X: -dir.Y, Y: dir.X}
	return math.Abs(n.Dot(b.p0)-a.off) <= tol && math.Abs(n.Dot(b.p1)-a.off) <= tol
}

// MergeArcs merges arcs of the same style, centre and radius whose angular
// ranges touch or overlap; complete 360° coverage becomes a full circle.
//
// tol is a distance in drawing units: centre and radius are compared after
// rounding to a multiple of tol (so two arcs whose centres straddle a
// rounding edge are not merged), and ranges merge when the gap between
// them is at most tol along the circle. A negative, NaN or infinite tol
// means 0: only arcs with exactly the same centre and radius whose ranges
// touch exactly merge.
//
// The result is a new slice; arcs is not modified. Kind is not checked:
// pieces with no positive radius (lines and Béziers as this package makes
// them) or a non-finite centre, radius, sweep or P0 are returned
// unchanged, as is an arc with no other arc on its circle.
// The arcs of a circle with more than one arc are replaced by new
// [KindArc] pieces with the first one's centre, radius and style that run
// counter-clockwise (Sweep > 0), whatever the input direction; a full
// circle starts and ends at angle 0. Output order: the pieces passed
// through unchanged (no positive radius, or non-finite) come first, in
// input order, then the merged and single arcs ordered by circle in order
// of first appearance. Merged arcs with zero sweep in the input can have
// Sweep 0. With tol 0, centres +0 and -0 are different circles (they are
// compared by their bits), so such arcs do not merge.
func MergeArcs(arcs []Piece, tol float64) []Piece {
	type key struct {
		st     drawing.Style
		cx, cy int64
		r      int64
	}
	// q quantises to tol. For tol 0, or a value too large to quantise
	// (the integer would overflow and far-apart arcs would share a key),
	// the exact value is the key.
	q := func(v float64) int64 {
		if x := v / tol; tol > 0 && math.Abs(x) < 1<<62 {
			return int64(math.Round(x))
		}
		return int64(math.Float64bits(v))
	}
	if math.IsNaN(tol) || tol < 0 || math.IsInf(tol, 0) {
		tol = 0
	}
	groups := map[key][]Piece{}
	var order []key
	var out []Piece
	for _, a := range arcs {
		if !(a.Radius > 0) || !finite(a.Center.X, a.Center.Y, a.Radius, a.Sweep, a.P0.X, a.P0.Y) {
			out = append(out, a) // nothing to merge it with
			continue
		}
		k := key{a.Style, q(a.Center.X), q(a.Center.Y), q(a.Radius)}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], a)
	}
	for _, k := range order {
		g := groups[k]
		if len(g) == 1 {
			out = append(out, g[0])
			continue
		}
		c, r := g[0].Center, g[0].Radius
		// normalise to CCW intervals [s, s+len)
		type iv struct{ s, e float64 }
		var ivs []iv
		for _, a := range g {
			if a.IsFullCircle() {
				ivs = []iv{{0, 2 * math.Pi}}
				break
			}
			s := a.StartAngle()
			sw := a.Sweep
			if sw < 0 {
				s += sw
				sw = -sw
			}
			s = math.Mod(s+4*math.Pi, 2*math.Pi)
			ivs = append(ivs, iv{s, s + sw})
		}
		sort.Slice(ivs, func(i, j int) bool { return ivs[i].s < ivs[j].s })
		angTol := tol / r // 0 for tol 0: only arcs that touch exactly merge
		var merged []iv
		for _, v := range ivs {
			if n := len(merged); n > 0 && v.s <= merged[n-1].e+angTol {
				merged[n-1].e = math.Max(merged[n-1].e, v.e)
			} else {
				merged = append(merged, v)
			}
		}
		// wrap-around join
		if n := len(merged); n > 1 && merged[n-1].e >= merged[0].s+2*math.Pi-angTol {
			merged[0].s = merged[n-1].s - 2*math.Pi
			merged[0].e = math.Max(merged[0].e, merged[n-1].e-2*math.Pi)
			merged = merged[:n-1]
		}
		for _, v := range merged {
			sw := v.e - v.s
			pt := func(a float64) drawing.Point { return drawing.Point{X: c.X + r*math.Cos(a), Y: c.Y + r*math.Sin(a)} }
			if sw >= 2*math.Pi-angTol {
				p0 := pt(0)
				out = append(out, Piece{Kind: KindArc, P0: p0, P1: p0, Center: c, Radius: r, Sweep: 2 * math.Pi, Style: g[0].Style})
				continue
			}
			out = append(out, Piece{Kind: KindArc, P0: pt(v.s), P1: pt(v.e), Center: c, Radius: r, Sweep: sw, Style: g[0].Style})
		}
	}
	return out
}

// ArcOptions are options for [ArcsFromSegments]. The zero value and nil
// are the defaults; a field that is zero or negative takes its default,
// except MaxArcSegments, where a negative value means no limit.
// NaN is neither, so it is not replaced: a NaN Tolerance or
// MaxDeviationPct turns the deviation check off (every vertex passes, and
// a spiral growing 30% per step can become one arc), so do not pass NaN.
type ArcOptions struct {
	// MaxTurn is the most the direction may change at one vertex of an
	// arc, in radians. Zero or negative means 30° (π/6).
	MaxTurn float64
	// MaxDeviationPct is the most a vertex may lie off the fitted circle,
	// in percent of the radius. Zero or negative means 1.
	MaxDeviationPct float64
	// MinSegments is the fewest segments that make an arc. Zero or negative
	// means 4.
	MinSegments int
	// Tolerance is the distance at which two points are the same, in
	// drawing units; a run that goes round and closes within it becomes a
	// full circle.
	// Zero or negative means 0.01.
	Tolerance float64
	// AbsDeviation, when positive, is a deviation in drawing units that
	// is always allowed (the coordinate quantisation of the source, such
	// as 0.06 pt in plotter output). It also switches from the circle
	// through three points to a least-squares fit, and caps the
	// percentage deviation at four times itself, so large, flat arcs
	// cannot drift visibly from the source.
	AbsDeviation float64
	// MaxArcSegments is the most segments one arc may span. Zero means
	// [DefaultMaxArcSegments]. A negative value means no limit, for
	// trusted input only: growing an arc re-checks every vertex it
	// spans, so a long smooth run of n points can then take time
	// quadratic in n (several seconds for 40,000 points and minutes
	// for 200,000 on a current x86-64 core).
	MaxArcSegments int
}

// DefaultMaxArcSegments is the default for [ArcOptions.MaxArcSegments]. Growing
// an arc re-checks every vertex it spans, so this bounds the work per
// vertex.
const DefaultMaxArcSegments = 128

// ArcsFromSegments scans a run of straight segments (a flattened polyline,
// given as consecutive points) and replaces the sub-runs that lie on a
// circle with arc pieces; the rest become line pieces. Every piece gets
// style st. opt may be nil for the defaults (see [ArcOptions]).
//
// The pieces run in order from pts[0] to the last point, each starting
// where the previous one ends: P0 of an arc is its first vertex and P1
// its last, and a run that goes round and closes within opt.Tolerance
// becomes one full circle. Zero-length segments are dropped, so fewer than two distinct
// points give no pieces. The result is a new slice; pts is neither
// modified nor kept.
func ArcsFromSegments(pts []drawing.Point, st drawing.Style, opt *ArcOptions) []Piece {
	var o ArcOptions
	if opt != nil {
		o = *opt
	}
	if o.MaxTurn <= 0 {
		o.MaxTurn = 30 * math.Pi / 180
	}
	if o.MaxDeviationPct <= 0 {
		o.MaxDeviationPct = 1
	}
	if o.MinSegments <= 0 {
		o.MinSegments = 4
	}
	if o.Tolerance <= 0 {
		o.Tolerance = 0.01
	}
	switch {
	case o.MaxArcSegments == 0:
		o.MaxArcSegments = DefaultMaxArcSegments
	case o.MaxArcSegments < 0:
		o.MaxArcSegments = math.MaxInt // no limit
	}
	maxTurn, devPct, minSegs, tol, absDev := o.MaxTurn, o.MaxDeviationPct, o.MinSegments, o.Tolerance, o.AbsDeviation
	var out []Piece
	n := len(pts)
	line := func(a, b drawing.Point) {
		if a.Dist(b) > 0 {
			out = append(out, Piece{Kind: KindLine, P0: a, P1: b, Style: st})
		}
	}
	turn := func(i int) float64 { // direction change at vertex i (between seg i-1 and seg i)
		d1 := pts[i].Sub(pts[i-1])
		d2 := pts[i+1].Sub(pts[i])
		return math.Atan2(d1.Cross(d2), d1.Dot(d2))
	}
	i := 0
	for i < n-1 {
		best := -1
		var bestArc Piece
		// try to grow an arc from i
		if i+minSegs < n {
			// All turns in (i, j) must share sign, be at most maxTurn
			// and be similar; they are checked once each as j grows.
			ok := true
			var sgn float64
			var tmin, tmax float64 = math.Inf(1), 0
			round := 0.0 // how far the run has turned, up to its last vertex
			checked := i + 1
			for j := i + minSegs; j < n && j-i <= o.MaxArcSegments; j++ {
				for k := checked; ok && k < j; k++ {
					checked = k + 1
					t := turn(k)
					if math.Abs(t) < 1e-6 || math.Abs(t) > maxTurn {
						ok = false
						break
					}
					if sgn == 0 {
						sgn = math.Copysign(1, t)
					} else if math.Copysign(1, t) != sgn {
						ok = false
						break
					}
					round += math.Abs(t)
					tmin = math.Min(tmin, math.Abs(t))
					tmax = math.Max(tmax, math.Abs(t))
				}
				if !ok || (tmax > 2.5*tmin+1e-3 && tmax-tmin > maxTurn*0.6) {
					break
				}
				mid := pts[(i+j)/2]
				if (j-i)%2 == 1 {
					mid = pts[(i+j)/2].Lerp(pts[(i+j)/2+1], 0.5)
				}
				c, r, okc := circleThrough(pts[i], mid, pts[j])
				if absDev > 0 {
					c, r, okc = FitCircle(pts[i : j+1])
				}
				if !okc {
					break
				}
				dev := math.Max(math.Max(r*devPct/100, tol*0.1), absDev)
				if absDev > 0 {
					// The percentage alone lets large, flat arcs drift
					// visibly from the source curve (a sampled sine
					// became 12 arcs with 1 mm kinks): cap it.
					dev = math.Min(dev, 4*absDev)
				}
				fits := true
				for k := i + 1; k < j; k++ {
					if math.Abs(pts[k].Dist(c)-r) > dev {
						fits = false
						break
					}
				}
				if !fits {
					break
				}
				arc := arcFromPoints(pts[i], mid, pts[j], c, r, st)
				if !sidesFit(pts[i:j+1], r, math.Abs(arc.Sweep), dev) {
					continue // the next vertices may make up for it
				}
				// Closed: the ends meet after going round, which turns by more
				// than a half even with three sides. A run that is no longer
				// than tol is a piece of an arc.
				if pts[j].Dist(pts[i]) < tol && round > math.Pi {
					arc.P1 = arc.P0
					arc.Sweep = math.Copysign(2*math.Pi, arc.Sweep)
				}
				best, bestArc = j, arc
			}
		}
		if best > 0 {
			out = append(out, bestArc)
			i = best
			continue
		}
		line(pts[i], pts[i+1])
		i++
	}
	return out
}

// sidesFit reports whether the segments of a run whose vertices lie on a
// circle of radius r can be sides of a polygon that stands for the arc
// of that circle that turns by sweep. The vertices alone do not tell an
// arc from a long line with a tiny bend at its end, or a hairpin, which
// turns back beside itself: those lie near two points, and circles as
// wide as the line is long pass through both. So a segment whose middle
// is more than dev off the circle needs a neighbour at least a tenth as
// long. And a run that goes out and comes back on a nearly flat circle
// is no arc round the far side of it: even the three sides of a triangle
// are 0.83 times as long as the circle through its corners.
func sidesFit(pts []drawing.Point, r, sweep, dev float64) bool {
	// The longest chord with its middle within dev of the circle.
	free := math.Inf(1)
	if dev < r {
		free = 2 * math.Sqrt(dev*(2*r-dev))
	}
	prev, sum := 0.0, 0.0 // length of the segment before, and of all
	for k := 1; k < len(pts); k++ {
		l := pts[k].Dist(pts[k-1])
		if l > free && prev < l/10 && (k+1 == len(pts) || pts[k+1].Dist(pts[k]) < l/10) {
			return false
		}
		prev = l
		sum += l
	}
	return sum >= r*sweep/2
}

// Chain is a sequence of connected pieces, as [Join] makes them: each
// piece starts exactly where the previous one ends. The zero value is an
// empty, open chain.
type Chain struct {
	// Pieces are the pieces in order of traversal.
	Pieces []Piece
	// Closed reports that the last piece ends exactly where the first
	// starts. A full circle is a closed chain of one piece.
	Closed bool
}

// Join links pieces with coincident end points (within tol, in drawing
// units) into chains. Pieces are only joined through nodes where exactly
// two piece ends meet and the styles match, so junctions (T-joints, wire
// branch points) remain separate entities. A point where more than 64
// ends crowd together counts as a junction. The 64 counts the ends in the
// neighbouring grid cells around the point, that is, within about 4·tol
// of it, not only the ends at the point itself. A tol of 0 joins only exactly
// equal ends; a negative or NaN tol joins nothing.
//
// Every piece appears in exactly one chain, as a copy: reversed where the
// chain runs through it backwards, and with its P0 moved onto the
// previous piece's P1 (and, for a closed chain, the last P1 onto the
// first P0) so the joints are exact. A full circle is a chain of its own.
// Chains come in the order of their first input piece. The result and its
// Pieces slices are new; pieces is not modified.
func Join(pieces []Piece, tol float64) []Chain {
	cell := tol * 2
	if cell <= 0 {
		cell = 1e-6
	}
	type ck struct{ x, y int64 }
	key := func(p drawing.Point) ck { return ck{int64(math.Floor(p.X / cell)), int64(math.Floor(p.Y / cell))} }
	// The first end in each cell, and the next one after each: ends are in
	// the order of the pieces, so they go in from the last to the first.
	grid := make(map[ck]end, len(pieces))
	next := make([]end, 2*len(pieces))
	for i := len(pieces) - 1; i >= 0; i-- {
		if pieces[i].IsFullCircle() {
			continue
		}
		for _, e := range [2]end{endOf(i, true), endOf(i, false)} {
			k := key(e.point(pieces))
			next[e] = noEnd
			if o, ok := grid[k]; ok {
				next[e] = o
			}
			grid[k] = e
		}
	}
	// near returns the ends at e, itself among them, and how many there are.
	near := func(e end) (res [3]end, n int) {
		p := e.point(pieces)
		k := key(p)
		// Callers only tell one or two ends from more, so stop at
		// three; a crowded cell (over 64 ends) counts as a junction,
		// which keeps the work per end bounded.
		seen := 0
		for dx := int64(-1); dx <= 1; dx++ {
			for dy := int64(-1); dy <= 1; dy++ {
				o, ok := grid[ck{k.x + dx, k.y + dy}]
				for ; ok && o != noEnd; o = next[o] {
					if seen++; seen > 64 {
						return res, 3
					}
					if o.point(pieces).Dist(p) <= tol {
						res[n] = o
						if n++; n == 3 {
							return res, n
						}
					}
				}
			}
		}
		return res, n
	}
	// partner returns the single other end meeting at e, if the node has degree 2.
	partner := func(e end) (end, bool) {
		ns, n := near(e)
		if n != 2 {
			return noEnd, false
		}
		o := ns[0]
		if o == e {
			o = ns[1]
		}
		if o == e || pieces[o.piece()].Style != pieces[e.piece()].Style {
			return noEnd, false
		}
		return o, true
	}
	// First only the order: the end at which each piece of a chain starts,
	// all chains one after the other, and where each of them stops.
	type run struct {
		stop   int
		closed bool
	}
	var runs []run
	starts := make([]end, 0, len(pieces))
	used := make([]bool, len(pieces))
	// follow adds the pieces that go on from the end e of a chain. It reports
	// whether that leads back to the piece i.
	follow := func(e end, i int) bool {
		for {
			o, ok := partner(e)
			if !ok {
				return false
			}
			if o.piece() == i {
				return true
			}
			if used[o.piece()] {
				return false
			}
			used[o.piece()] = true
			starts = append(starts, o)
			e = o.other()
		}
	}
	for i := range pieces {
		if used[i] {
			continue
		}
		used[i] = true
		from := len(starts)
		starts = append(starts, endOf(i, false))
		if pieces[i].IsFullCircle() {
			runs = append(runs, run{len(starts), true})
			continue
		}
		closed := follow(endOf(i, true), i)
		if !closed {
			// Backward from P0: these come before the others, the last one
			// first, and run the other way.
			mid := len(starts)
			follow(endOf(i, false), i)
			seq := starts[from:]
			for k := mid - from; k < len(seq); k++ {
				seq[k] = seq[k].other()
			}
			slices.Reverse(seq[:mid-from])
			slices.Reverse(seq)
			if n := len(seq); n > 2 && seq[0].point(pieces).Dist(seq[n-1].other().point(pieces)) <= tol {
				// closed through a degree-2 node already consumed
				_, closed = partner(endOf(i, false))
			}
		}
		runs = append(runs, run{len(starts), closed})
	}
	if len(runs) == 0 {
		return nil
	}
	grid, next, used = nil, nil, nil // for the collector, before the pieces are copied

	chains := make([]Chain, len(runs))
	from := 0
	for c, r := range runs {
		seq := make([]Piece, r.stop-from)
		for k, e := range starts[from:r.stop] {
			seq[k] = pieces[e.piece()]
			if e.atEnd() {
				seq[k] = seq[k].Reverse()
			}
			if k > 0 {
				seq[k].P0 = seq[k-1].P1 // snap the joints exactly
			}
		}
		if r.closed && len(seq) > 1 {
			seq[len(seq)-1].P1 = seq[0].P0
		}
		chains[c] = Chain{Pieces: seq, Closed: r.closed}
		from = r.stop
	}
	return chains
}

// end is an end of one of the pieces that Join gets.
type end int

const noEnd end = -1

func endOf(piece int, atEnd bool) end {
	e := end(piece) * 2
	if atEnd {
		e++
	}
	return e
}

func (e end) piece() int  { return int(e) / 2 }
func (e end) atEnd() bool { return e&1 != 0 } // P1, not P0
func (e end) other() end  { return e ^ 1 }

func (e end) point(pieces []Piece) drawing.Point {
	if e.atEnd() {
		return pieces[e.piece()].P1
	}
	return pieces[e.piece()].P0
}

// PurgeCollinear merges consecutive straight pieces in a chain that are
// collinear within tol (drawing units): a run of lines that keep going the
// same way becomes one line from the first P0 to the last P1, as long as
// every vertex removed stays within tol of it. At most 4096 vertices are
// removed from one line. Arcs and Béziers are kept, and the joint between
// the last and the first piece of a closed chain is kept too. Styles are
// not compared ([Join] only chains pieces of one style).
//
// It returns c with a new Pieces slice and the same Closed; c.Pieces is
// not modified. The exception is a chain of fewer than two pieces, which
// is returned as it is, sharing c's Pieces slice: changing a piece of the
// result then changes the input.
func PurgeCollinear(c Chain, tol float64) Chain {
	if len(c.Pieces) < 2 {
		return c
	}
	out := []Piece{c.Pieces[0]}
	// absorbed holds the vertices merged into the last line, which must
	// all stay within tol of it; checking only the newest one lets the
	// error accumulate along a gently curving polyline.
	var absorbed []drawing.Point
	for _, p := range c.Pieces[1:] {
		last := &out[len(out)-1]
		if last.Kind == KindLine && p.Kind == KindLine && len(absorbed) < 4096 {
			d := p.P1.Sub(last.P0)
			if l := d.Len(); l > 0 && last.P1.Sub(last.P0).Dot(p.P1.Sub(p.P0)) > 0 {
				ok := math.Abs(d.Cross(last.P1.Sub(last.P0)))/l <= tol
				for _, q := range absorbed {
					if !ok {
						break
					}
					ok = math.Abs(d.Cross(q.Sub(last.P0)))/l <= tol
				}
				if ok {
					absorbed = append(absorbed, last.P1)
					last.P1 = p.P1
					continue
				}
			}
		}
		absorbed = absorbed[:0]
		out = append(out, p)
	}
	c.Pieces = out
	return c
}

// FitCircle returns the least-squares (Kåsa) circle through the points:
// its centre and radius in drawing units, and true. It returns false (and
// zeros) if there are fewer than three points, they are collinear (to
// within a tolerance relative to their spread) or a value is not finite.
func FitCircle(pts []drawing.Point) (drawing.Point, float64, bool) {
	n := float64(len(pts))
	if n < 3 {
		return drawing.Point{}, 0, false
	}
	var mx, my float64
	for _, p := range pts {
		mx += p.X
		my += p.Y
	}
	mx /= n
	my /= n
	var suu, svv, suv, suuu, svvv, suvv, svuu float64
	for _, p := range pts {
		u, v := p.X-mx, p.Y-my
		suu += u * u
		svv += v * v
		suv += u * v
		suuu += u * u * u
		svvv += v * v * v
		suvv += u * v * v
		svuu += v * u * u
	}
	det := suu*svv - suv*suv
	// Relative to the spread, so that the answer does not depend on the
	// units: det is 0 for collinear points.
	if !(det > 1e-13*suu*svv) || !finite(det) {
		return drawing.Point{}, 0, false
	}
	b1 := 0.5 * (suuu + suvv)
	b2 := 0.5 * (svvv + svuu)
	uc := (b1*svv - b2*suv) / det
	vc := (b2*suu - b1*suv) / det
	r := math.Sqrt(uc*uc + vc*vc + (suu+svv)/n)
	return drawing.Point{X: uc + mx, Y: vc + my}, r, true
}

// FitEllipseAxis fits an axis-aligned ellipse to points (least squares on
// A·x² + C·y² + D·x + E·y = 1 around the centroid) and returns its centre and
// semi-axes along x and y, plus the largest deviation of a point from it
// (an approximate distance, measured along the line through the centre),
// all in drawing units, and true. It does not fit rotated ellipses. It
// returns zeros and false if there are fewer than six points, they do not
// lie on an ellipse (the fit is not one) or a value is not finite.
func FitEllipseAxis(pts []drawing.Point) (c drawing.Point, ax, ay, maxDev float64, ok bool) {
	n := len(pts)
	if n < 6 {
		return
	}
	var mx, my float64
	for _, p := range pts {
		mx += p.X
		my += p.Y
	}
	mx /= float64(n)
	my /= float64(n)
	// Work in units of the spread of the points, so that the pivot
	// tests below do not depend on the scale of the drawing.
	var sp float64
	for _, p := range pts {
		sp += (p.X-mx)*(p.X-mx) + (p.Y-my)*(p.Y-my)
	}
	sp = math.Sqrt(sp / float64(n))
	if !(sp > 0) || !finite(sp, mx, my) {
		return
	}
	// normal equations for [A C D E]
	var m [4][5]float64
	for _, p := range pts {
		u, v := (p.X-mx)/sp, (p.Y-my)/sp
		row := [4]float64{u * u, v * v, u, v}
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				m[i][j] += row[i] * row[j]
			}
			m[i][4] += row[i]
		}
	}
	// Gaussian elimination with partial pivoting
	for col := 0; col < 4; col++ {
		piv := col
		for r := col + 1; r < 4; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[piv][col]) {
				piv = r
			}
		}
		if math.Abs(m[piv][col]) < 1e-18 {
			return
		}
		m[col], m[piv] = m[piv], m[col]
		for r := 0; r < 4; r++ {
			if r == col {
				continue
			}
			f := m[r][col] / m[col][col]
			for k := col; k < 5; k++ {
				m[r][k] -= f * m[col][k]
			}
		}
	}
	A, C, D, E := m[0][4]/m[0][0], m[1][4]/m[1][1], m[2][4]/m[2][2], m[3][4]/m[3][3]
	if A <= 0 || C <= 0 {
		return
	}
	u0, v0 := -D/(2*A), -E/(2*C)
	k := 1 + A*u0*u0 + C*v0*v0
	if k <= 0 {
		return
	}
	ax, ay = math.Sqrt(k/A)*sp, math.Sqrt(k/C)*sp
	c = drawing.Point{X: u0*sp + mx, Y: v0*sp + my}
	for _, p := range pts {
		dx, dy := p.X-c.X, p.Y-c.Y
		v := dx*dx/(ax*ax) + dy*dy/(ay*ay)
		d := math.Abs(math.Sqrt(v)-1) * math.Hypot(dx, dy) / math.Max(math.Sqrt(v), 1e-9)
		maxDev = math.Max(maxDev, d)
	}
	return c, ax, ay, maxDev, true
}

// finite reports whether every value is a finite number.
func finite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}
