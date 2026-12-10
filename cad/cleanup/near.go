package cleanup

import (
	"math"
	"sort"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// DefaultNearAngle is the largest difference in direction, in radians
// (2°), between two pieces that [MergeNearCollinear] merges when
// [NearOptions.Angle] is zero.
const DefaultNearAngle = 2 * math.Pi / 180

// NearOptions says how far from collinear two line pieces may be for
// [MergeNearCollinear] to merge them. Offset and Gap are distances in
// drawing units. For lines traced from a scan (image/vectorize), half the
// stroke width for Offset and two stroke widths for Gap are a good start.
type NearOptions struct {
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
// MergeNearCollinear, nearCellCap the most entries looked at in one grid
// cell and nearRunCap the most pieces merged into one line; together they
// keep the work linear in the input.
const (
	nearSampleCap = 256
	nearCellCap   = 64
	nearRunCap    = 256
)

// MergeNearCollinear merges line pieces of the same style that continue
// one another almost in a straight line, as the pieces of one line traced
// from a scan do, into single lines. [MergeCollinear] needs directions
// equal to within about 5 µrad; here two pieces merge when their
// directions differ by at most o.Angle, both ends of the shorter lie
// within o.Offset of the longer one's line, and the gap between them
// along it is at most o.Gap (or they overlap). Merging stops where the
// line would stray: each merged line is the best fit (weighted by length)
// through the ends of the pieces it replaces, and every one of those ends
// lies within o.Offset of it, so a gently curving run of pieces (an arc
// traced as lines) is merged only in stretches that stay that straight.
// A merged line runs from the first to the last of those ends as
// projected onto it, in the direction of the first piece it replaces.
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
// piece is entered in it at most 256 times, at most 64 entries are looked
// at in one grid cell (so in very crowded places some pieces that could
// merge may not), and at most 256 pieces are merged into one line.
func MergeNearCollinear(lines []Piece, o NearOptions) []Piece {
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

	// Union-find over the pieces that pass the pair test.
	parent := make([]int, len(lines))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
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
	seen := make([]int, len(lines)) // last i that looked at each piece, plus 1
	for i := range recs {
		if !ok[i] {
			continue
		}
		for _, c := range cellsOf[i] {
			for dx := int64(-1); dx <= 1; dx++ {
				for dy := int64(-1); dy <= 1; dy++ {
					es := grid[ck{c.x + dx, c.y + dy}]
					if len(es) > nearCellCap {
						es = es[:nearCellCap]
					}
					for _, e := range es {
						j := int(e)
						if j <= i || !ok[j] || seen[j] == i+1 {
							continue
						}
						seen[j] = i + 1
						if pair(i, j) {
							if ri, rj := find(i), find(j); ri != rj {
								parent[max(ri, rj)] = min(ri, rj)
							}
						}
					}
				}
			}
		}
	}

	// Gather clusters, each in input order.
	members := map[int][]int{}
	for i := range lines {
		if ok[i] {
			r := find(i)
			members[r] = append(members[r], i)
		}
	}
	out := make([]Piece, 0, len(lines))
	place := make([][]Piece, len(lines)) // output pieces placed at an input index
	for i := range lines {
		if !ok[i] {
			place[i] = []Piece{lines[i]}
			continue
		}
		ms, root := members[i], i
		if len(ms) == 0 || ms[0] != i {
			continue // not the first piece of its cluster
		}
		if len(ms) == 1 {
			place[i] = []Piece{lines[i]}
			continue
		}
		// Order the cluster along its overall direction (the first
		// piece's, which every member is within Angle of) and merge runs
		// that stay within off of their fitted line.
		u := recs[root].dir
		mid := func(k int) float64 { return u.Dot(recs[k].p.P0.Add(recs[k].p.P1)) / 2 }
		sort.SliceStable(ms, func(a, b int) bool { return mid(ms[a]) < mid(ms[b]) })
		var run []int
		hi := 0.0
		flush := func() {
			if len(run) == 0 {
				return
			}
			first := run[0]
			for _, k := range run {
				first = min(first, k)
			}
			if len(run) == 1 {
				place[first] = append(place[first], lines[first])
			} else if p, good := fitRun(lines, run, off, recs[first].dir); good {
				p.Style = lines[first].Style
				place[first] = append(place[first], p)
			} else { // not reached: runs grow only while they fit
				for _, k := range run {
					place[first] = append(place[first], lines[k])
				}
			}
			run = run[:0]
		}
		for _, k := range ms {
			s0, s1 := u.Dot(recs[k].p.P0), u.Dot(recs[k].p.P1)
			lo := math.Min(s0, s1)
			if len(run) > 0 && len(run) < nearRunCap && lo <= hi+gap {
				if _, good := fitRun(lines, append(run, k), off, u); good {
					run = append(run, k)
					hi = math.Max(hi, math.Max(s0, s1))
					continue
				}
			}
			flush()
			run = append(run, k)
			hi = math.Max(s0, s1)
		}
		flush()
	}
	for i := range place {
		out = append(out, place[i]...)
	}
	return out
}

// fitRun fits a line through the ends of lines[run...], each end
// weighted by half its piece's length, and reports whether every end is
// within off of it. The line runs from the smallest to the largest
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
	good := finite(m.X, m.Y, th)
	for _, k := range run {
		for _, p := range []drawing.Point{lines[k].P0, lines[k].P1} {
			d := p.Sub(m)
			if math.Abs(n.Dot(d)) > off {
				good = false
			}
			t := u.Dot(d)
			lo, hi = math.Min(lo, t), math.Max(hi, t)
		}
	}
	if !good {
		return Piece{}, false
	}
	return Piece{Kind: KindLine, P0: m.Add(u.Scale(lo)), P1: m.Add(u.Scale(hi))}, true
}
