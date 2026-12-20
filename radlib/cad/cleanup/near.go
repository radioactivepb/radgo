package cleanup

import (
	"math"
	"slices"
	"sort"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// DefaultNearAngle is the largest difference in direction, in radians
// (2°), between two pieces that [MergeNearCollinear] merges when
// [NearCollinearOptions.Angle] is zero.
const DefaultNearAngle = 2 * math.Pi / 180

// NearCollinearOptions says how far from collinear two line pieces may be for
// [MergeNearCollinear] to merge them. Offset and Gap are distances in
// drawing units. For lines traced from a scan (image/vectorize), half the
// stroke width for Offset and two stroke widths for Gap are a good start.
type NearCollinearOptions struct {
	// Offset is how far every end of every piece may lie from the line
	// that replaces them. Zero merges only exactly collinear pieces.
	Offset float64
	// Gap is the largest gap along the line between two pieces that
	// merge. Overlapping pieces merge whatever the overlap. Zero merges
	// only pieces that touch or overlap.
	Gap float64
	// Angle is the largest difference in direction, in radians, between
	// two pieces that merge. Zero means DefaultNearAngle; it is at most
	// π/4.
	Angle float64
}

// nearSampleCap is the most grid samples one piece is entered at in
// MergeNearCollinear, nearCellCap the most entries one piece looks at in
// one grid cell, nearAdjCap the most neighbours kept for one piece and
// nearRunCap the most pieces merged into one line; together they keep
// the work linear in the input.
const (
	nearSampleCap = 256
	nearCellCap   = 64
	nearAdjCap    = 16
	nearRunCap    = 256
)

// MergeNearCollinear merges line pieces of the same style that continue
// one another almost in a straight line, as the pieces of one line traced
// from a scan do, into single lines. [MergeCollinear] needs directions
// equal to within about 5 µrad; here two pieces merge when their
// directions differ by at most o.Angle, both ends of the shorter lie
// within o.Offset of the longer one's line, and the gap between them
// along it is at most o.Gap (or they overlap). Each merged line replaces
// a run of such pieces, each joined to the run through one of these
// pairs, and is fitted through their ends: the least-squares line
// (weighted by length), moved across to midway between the farthest ends
// on either side when an end is more than o.Offset from it. A run takes
// a piece only while every one of its ends stays within o.Offset of that
// line, so a gently curving run of pieces (an arc traced as lines) is
// merged in stretches that stay that straight, close to the fewest that
// fit. Runs are grown greedily, each from the pieces next to the last,
// so the count may be one or two above the fewest. A merged line runs
// from the first to the last of the ends as projected onto it, in the
// direction of the first piece it replaces.
//
// A NaN, negative or infinite Offset or Gap is treated as 0, and a NaN,
// negative or infinite Angle as zero (the default). Kind is not checked:
// pass only [KindLine] pieces. Pieces with NaN or infinite coordinates or
// zero length are returned unchanged. The output keeps the input order:
// a piece that merges with nothing is returned as it was, at its place,
// and a merged line (a new [KindLine] piece with only P0, P1 and the
// style set) takes the place of the first piece it replaces. The result
// is a new slice; lines is not modified.
//
// Work is linear in the input: pieces are found through a grid, each
// piece is entered in it at most 256 times, each piece looks at most at
// the 64 entries that follow it in one grid cell and keeps at most 16
// neighbours (so in very crowded places some pieces that could merge may
// not), and at most 256 pieces are merged into one line.
func MergeNearCollinear(lines []Piece, o NearCollinearOptions) []Piece {
	off, gap, ang := o.Offset, o.Gap, o.Angle
	if !(off >= 0) || math.IsInf(off, 0) {
		off = 0
	}
	if !(gap >= 0) || math.IsInf(gap, 0) {
		gap = 0
	}
	if !(ang > 0) || math.IsInf(ang, 0) {
		ang = DefaultNearAngle
	}
	ang = math.Min(ang, math.Pi/4)
	cosAng := math.Cos(ang)

	type rec struct {
		p   Piece
		dir drawing.Point // unit direction
		l   float64
	}
	recs := make([]rec, len(lines))
	ok := make([]bool, len(lines))
	maxLen := 0.0
	for i, p := range lines {
		recs[i].p = p
		if !finite(p.P0.X, p.P0.Y, p.P1.X, p.P1.Y) {
			continue
		}
		d := p.P1.Sub(p.P0)
		l := d.Len()
		if !(l > 0) || !finite(l) {
			continue
		}
		recs[i].dir, recs[i].l = d.Scale(1/l), l
		ok[i] = true
		maxLen = math.Max(maxLen, l)
	}

	pair := func(i, j int) bool {
		a, b := recs[i], recs[j]
		if lines[i].Style != lines[j].Style {
			return false
		}
		if math.Abs(a.dir.Dot(b.dir)) < cosAng {
			return false
		}
		if a.l < b.l || a.l == b.l && j < i {
			a, b = b, a
		}
		n := drawing.Point{X: -a.dir.Y, Y: a.dir.X}
		if math.Abs(n.Dot(b.p.P0.Sub(a.p.P0))) > off || math.Abs(n.Dot(b.p.P1.Sub(a.p.P0))) > off {
			return false
		}
		s0, s1 := a.dir.Dot(b.p.P0.Sub(a.p.P0)), a.dir.Dot(b.p.P1.Sub(a.p.P0))
		if s0 > s1 {
			s0, s1 = s1, s0
		}
		return s0 <= a.l+gap && s1 >= -gap
	}

	// Grid: each piece is entered at points every step along it; cells
	// are 4·step wide, so two pieces within reach of each other have
	// entries in the same or neighbouring cells.
	reach := 2*off + gap
	step := math.Max(reach, maxLen/nearSampleCap)
	if !(step > 0) || !finite(step) {
		step = math.Max(maxLen, 1)
	}
	cell := 4 * step
	type ck struct{ x, y int64 }
	key := func(p drawing.Point) (ck, bool) {
		x, y := math.Floor(p.X/cell), math.Floor(p.Y/cell)
		if math.Abs(x) > 1<<60 || math.Abs(y) > 1<<60 {
			return ck{}, false
		}
		return ck{int64(x), int64(y)}, true
	}
	grid := map[ck][]int32{}
	cellsOf := make([][]ck, len(lines))
	for i, r := range recs {
		if !ok[i] {
			continue
		}
		n := min(int(r.l/step)+1, nearSampleCap)
		var last ck
		for k := 0; k <= n; k++ {
			c, good := key(r.p.P0.Add(r.dir.Scale(r.l * float64(k) / float64(n))))
			if !good {
				ok[i] = false
				break
			}
			if k > 0 && c == last {
				continue
			}
			last = c
			cellsOf[i] = append(cellsOf[i], c)
			grid[c] = append(grid[c], int32(i))
		}
	}

	// Neighbours: the pairs that pass the test, at most nearAdjCap kept
	// for each piece. A cell's entries are in index order, so each piece
	// looks at the nearCellCap entries after its own place: crowded
	// cells still chain together, at the same cost as looking at the
	// first nearCellCap.
	// Half of each piece's slots hold later pieces and half earlier
	// ones, so in a crowd the earliest pieces cannot fill every list.
	adj := make([]int32, len(lines)*nearAdjCap)
	nfwd := make([]uint8, len(lines))
	nback := make([]uint8, len(lines))
	link := func(i, j int) {
		if int(nfwd[i]) < nearAdjCap/2 {
			adj[i*nearAdjCap+int(nfwd[i])] = int32(j)
			nfwd[i]++
		}
		if int(nback[j]) < nearAdjCap/2 {
			adj[j*nearAdjCap+nearAdjCap/2+int(nback[j])] = int32(i)
			nback[j]++
		}
	}
	neighbours := func(i int) [][]int32 {
		b := i * nearAdjCap
		return [][]int32{adj[b : b+int(nfwd[i])], adj[b+nearAdjCap/2 : b+nearAdjCap/2+int(nback[i])]}
	}
	seen := make([]int, len(lines)) // last i that looked at each piece, plus 1
	for i := range recs {
		if !ok[i] {
			continue
		}
		for _, c := range cellsOf[i] {
			for dx := int64(-1); dx <= 1; dx++ {
				for dy := int64(-1); dy <= 1; dy++ {
					es := grid[ck{c.x + dx, c.y + dy}]
					at := sort.Search(len(es), func(k int) bool { return int(es[k]) > i })
					es = es[at:min(len(es), at+nearCellCap)]
					for _, e := range es {
						j := int(e)
						if !ok[j] || seen[j] == i+1 {
							continue
						}
						seen[j] = i + 1
						if pair(i, j) {
							link(i, j)
						}
					}
				}
			}
		}
	}

	// Runs: grow each from a seed through neighbouring pieces (each
	// within ang of the one it joins through), taking a piece while the
	// run's refitted line stays within off of every end. Seeds are first
	// the pieces next to the run just made, so a chain (a traced arc) is
	// walked from one end of a run to the next, then the rest in input
	// order.
	place := make([][]Piece, len(lines)) // output pieces placed at an input index
	used := make([]bool, len(lines))
	tried := make([]int, len(lines)) // last run that tried each piece, plus 1
	var run, queue, seeds []int
	runs := 0
	grow := func(seed int) {
		runs++
		run = append(run[:0], seed)
		used[seed] = true
		fit := lines[seed]
		u := recs[seed].dir
		queue = append(queue[:0], seed)
		for q := 0; q < len(queue) && len(run) < nearRunCap; q++ {
			for _, es := range neighbours(queue[q]) {
				for _, e := range es {
					k := int(e)
					if used[k] || tried[k] == runs || len(run) >= nearRunCap {
						continue
					}
					tried[k] = runs
					// Cheap test first: both ends within twice off of
					// the current fit line (the refit may move the
					// line toward them).
					n := drawing.Point{X: -u.Y, Y: u.X}
					if math.Abs(n.Dot(lines[k].P0.Sub(fit.P0))) > 2*off ||
						math.Abs(n.Dot(lines[k].P1.Sub(fit.P0))) > 2*off {
						continue
					}
					p, good := fitRun(lines, append(run, k), off, recs[seed].dir)
					if !good {
						continue
					}
					run = append(run, k)
					used[k] = true
					queue = append(queue, k)
					fit = p
					if d := p.P1.Sub(p.P0); d.Len() > 0 {
						u = d.Scale(1 / d.Len())
					}
				}
			}
		}
		first := slices.Min(run)
		switch p, good := fitRun(lines, run, off, recs[first].dir); {
		case len(run) == 1:
			place[first] = append(place[first], lines[first])
		case good:
			p.Style = lines[first].Style
			place[first] = append(place[first], p)
		default: // not reached: the run was fitted with the same ends
			for _, k := range run {
				place[first] = append(place[first], lines[k])
			}
		}
		for _, m := range run {
			for _, es := range neighbours(m) {
				for _, e := range es {
					if !used[e] {
						seeds = append(seeds, int(e))
					}
				}
			}
		}
	}
	for i := range lines {
		if !ok[i] {
			place[i] = []Piece{lines[i]}
			continue
		}
		if used[i] {
			continue
		}
		grow(i)
		for len(seeds) > 0 {
			k := seeds[len(seeds)-1]
			seeds = seeds[:len(seeds)-1]
			if !used[k] {
				grow(k)
			}
		}
	}
	out := make([]Piece, 0, len(lines))
	for i := range place {
		out = append(out, place[i]...)
	}
	return out
}

// fitRun fits a line through the ends of lines[run...]: the least-squares
// fit, each end weighted by half its piece's length, moved across to
// midway between the farthest ends on either side when an end is more
// than off from it. It reports whether every end is within off of it. The line runs from the smallest to the largest
// projection of an end, pointing the way of along.
func fitRun(lines []Piece, run []int, off float64, along drawing.Point) (Piece, bool) {
	var sw, mx, my float64
	for _, k := range run {
		w := lines[k].P0.Dist(lines[k].P1) / 2
		sw += 2 * w
		mx += w * (lines[k].P0.X + lines[k].P1.X)
		my += w * (lines[k].P0.Y + lines[k].P1.Y)
	}
	m := drawing.Point{X: mx / sw, Y: my / sw}
	var cxx, cyy, cxy float64
	for _, k := range run {
		w := lines[k].P0.Dist(lines[k].P1) / 2
		for _, p := range []drawing.Point{lines[k].P0, lines[k].P1} {
			d := p.Sub(m)
			cxx += w * d.X * d.X
			cyy += w * d.Y * d.Y
			cxy += w * d.X * d.Y
		}
	}
	th := 0.5 * math.Atan2(2*cxy, cxx-cyy)
	u := drawing.Point{X: math.Cos(th), Y: math.Sin(th)}
	if u.Dot(along) < 0 {
		u = u.Scale(-1)
	}
	n := drawing.Point{X: -u.Y, Y: u.X}
	lo, hi := math.Inf(1), math.Inf(-1)
	nlo, nhi := math.Inf(1), math.Inf(-1)
	for _, k := range run {
		for _, p := range []drawing.Point{lines[k].P0, lines[k].P1} {
			d := p.Sub(m)
			t, s := u.Dot(d), n.Dot(d)
			lo, hi = math.Min(lo, t), math.Max(hi, t)
			nlo, nhi = math.Min(nlo, s), math.Max(nhi, s)
		}
	}
	// When an end is farther than off from the least-squares line, move
	// the line across to midway between the farthest ends on either
	// side: for a curving run that allows a longer stretch (the
	// least-squares line leaves two thirds of the bulge on one side).
	if math.Max(-nlo, nhi) > off {
		m = m.Add(n.Scale((nlo + nhi) / 2))
	}
	if !finite(m.X, m.Y, th) || (nhi-nlo)/2 > off {
		return Piece{}, false
	}
	return Piece{Kind: KindLine, P0: m.Add(u.Scale(lo)), P1: m.Add(u.Scale(hi))}, true
}
