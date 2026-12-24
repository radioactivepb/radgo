package docscan

import (
	"image"
	"math"
	"slices"
)

// checkOutline is checkSides for outlines put together from lines, which
// need stronger proof than those of a bright region: lines cross
// anywhere, and an outline can be made of the sides of different things.
// small is g reduced by the factor f, ink closed away. Every side that is
// not cut must pass checkSide, its edge must end at its corners (goesOn),
// and the paper must reach up to it (deskInside). At most one corner may
// be hidden, and nothing may run through the outline from side to side
// (splitAcross). A picture in a frame is no sheet: some of the sides must
// have more than a dark band beyond them.
func checkOutline(g, small *image.Gray, s Sheet, f int) bool {
	if !shapeOK(g, s) {
		return false
	}
	var contrast [4]float64
	var hidden [4]bool // by corner
	framed, least := true, math.Inf(1)
	for i := range 4 {
		if s.Cut[i] {
			continue
		}
		c, ok := checkSide(g, s, i, f)
		if !ok || goesOn(g, s, i, c.contrast) {
			return false
		}
		contrast[i], least = c.contrast, math.Min(least, c.contrast)
		framed = framed && c.framed
		for e, h := range c.hidden {
			hidden[(i+e)%4] = hidden[(i+e)%4] || h
		}
	}
	n := 0
	for _, h := range hidden {
		if h {
			n++
		}
	}
	if n > 1 || framed {
		return false
	}
	for i := range 4 {
		if !s.Cut[i] && deskInside(small, s, i, f, least) {
			return false
		}
	}
	return !splitAcross(g, s, contrast, least)
}

// frameWidth is the widest dark frame around a picture, in pixels of the
// reduced copy, that checkSide knows for one.
const frameWidth = 60

// sideCheck is what checkSide finds out about a side.
type sideCheck struct {
	contrast float64 // the median step across it
	hidden   [2]bool // whether no edge leads up to its start and its end
	framed   bool    // whether there is only a dark band beyond it
}

// checkSide checks side i of s, which is not cut, on its own. It must
//
//   - follow a dark-to-bright step over most of its length, and near a
//     side that is cut up to the photo's edge;
//   - have paper at both ends (cornerEmpty);
//   - stand out from the steps beside it, which on cloth, wood or
//     gravel are as large;
//   - have something darker than the paper beyond it, not just a dark
//     line: a drawing's border is no sheet.
func checkSide(g *image.Gray, s Sheet, i, f int) (c sideCheck, ok bool) {
	sd, ok := sideOf(s.Corners, i)
	if !ok {
		return c, false
	}
	reach := sideReach(g)
	const samples = 40
	var steps, levels, place, beside [samples]float64
	good, n, dark, band := 0, 0, 0, 0
	// near counts the samples in the first and the last sixth.
	var near, nearGood [2]int
	for k := range samples {
		t := 0.03 + 0.94*float64(k)/(samples-1)
		p := sd.at(t)
		if !sd.probeFits(g, p, reach) {
			continue
		}
		step, in, _, _ := sd.step(g, p, reach, 1)
		steps[n], levels[n], place[n] = step, in, t
		n++
		end := int(t * 6)
		if end == 0 || end == 5 {
			near[end/5]++
		}
		if step < edgeMinStep {
			continue
		}
		good++
		if end == 0 || end == 5 {
			nearGood[end/5]++
		}
		// Beyond the widest line closeInk leaves of a drawing.
		beyond := 0.0
		for _, d := range [2]float64{9, 15} {
			if o := sd.in(p, -d*float64(f)); inImage(g, o) {
				beyond = math.Max(beyond, levelAt(g, o))
			}
		}
		if in-beyond >= step/3 {
			dark++
		}
		for d := 20; d <= frameWidth; d += 5 {
			if o := sd.in(p, -float64(d*f)); inImage(g, o) && in-levelAt(g, o) < step/3 {
				band++
				break
			}
		}
	}
	if 2*n < samples || float64(good) < 0.7*float64(n) || 2*dark < good || cornerEmpty(place[:n], steps[:n], levels[:n]) {
		return c, false
	}
	for e := range c.hidden {
		if near[e] > 0 && 2*nearGood[e] >= near[e] {
			continue
		}
		if !s.Cut[(i+3+2*e)%4] {
			c.hidden[e] = true
		} else if near[e] > 0 {
			return c, false
		}
	}
	c.framed = 3*band >= 2*good
	slices.Sort(steps[:n])
	c.contrast = steps[n/2]
	// The same along lines beside the side, on the quietest of them: the
	// paper may have ink and the desk a pattern, but not both.
	quiet := math.Inf(1)
	for _, d := range [4]float64{-3, -2, 2, 3} {
		m := 0
		for k := range samples {
			p := sd.in(sd.at(0.1+0.8*float64(k)/(samples-1)), d*(reach+6))
			if sd.probeFits(g, p, reach) {
				beside[m], _, _, _ = sd.step(g, p, reach, 1)
				m++
			}
		}
		if 2*m >= samples {
			slices.Sort(beside[:m])
			quiet = math.Min(quiet, beside[m/2])
		}
	}
	return c, c.contrast >= 2*quiet
}

// cornerEmpty reports whether at an end of a side there is no paper: no
// step, and it is darker there inside the outline than where the steps
// begin. Something bright that hides a corner is not. place holds the
// samples' places along the side, 0 to 1, in order; there must be a step
// at one of them.
func cornerEmpty(place, steps, levels []float64) bool {
	for range 2 {
		first := slices.IndexFunc(steps, func(v float64) bool { return v >= edgeMinStep })
		empty, n := 0, 0
		for k, t := range place {
			if math.Abs(t-place[0]) > 1./6-0.03 {
				break
			}
			n++
			if k < first && levels[k] < levels[first]-steps[first]/2 {
				empty++
			}
		}
		if 3*empty > n {
			return true
		}
		// The same from the other end.
		place, steps, levels = slices.Clone(place), slices.Clone(steps), slices.Clone(levels)
		slices.Reverse(place)
		slices.Reverse(steps)
		slices.Reverse(levels)
	}
	return false
}

// deskInside reports whether along a third of side i of s a step up runs
// inside, near the side, to a level above the one right by the side: the
// paper's edge is there then, and the outline runs along something else
// beside it. v is the photo reduced by the factor f, ink closed away, and
// least the smallest of the median steps across the sides.
func deskInside(v *image.Gray, s Sheet, i, f int, least float64) bool {
	for k := range s.Corners {
		s.Corners[k].X /= float64(f)
		s.Corners[k].Y /= float64(f)
	}
	sd, ok := sideOf(s.Corners, i)
	if !ok {
		return true
	}
	const samples, zone, depth = 36, 12, 50
	level := math.Max(edgeMinStep, least/3)
	at := func(k int) float64 { return 0.03 + 0.94*float64(k)/(samples-1) }
	var up [samples]float64 // how far inside the step is, 0 for none
	for k := range up {
		p := sd.at(at(k))
		// sum[d] adds up the levels from 0 to d pixels inside.
		var sum [depth + 1]float64
		for d := 1; d <= depth; d++ {
			q := sd.in(p, float64(d))
			if !inImage(v, q) {
				break
			}
			sum[d] = sum[d-1] + levelAt(v, q)
			if d < 11 {
				continue
			}
			in, before, after := (sum[5]-sum[2])/3, (sum[d-4]-sum[d-7])/3, (sum[d]-sum[d-3])/3
			if after-before >= level && after-in >= level {
				up[k] = float64(d) - 3.5
				break
			}
		}
	}
	for from := 0; from+zone <= samples; from += zone / 2 {
		var pts []Point
		for k := from; k < from+zone; k++ {
			if up[k] > 0 {
				pts = append(pts, sd.in(sd.at(at(k)), up[k]))
			}
		}
		if 3*len(pts) >= 2*zone && !crossesOut(v, s.Corners, i, fitLine(pts), level/2) {
			return true
		}
	}
	return false
}

// crossesOut reports whether the step along l, up by level or more towards
// the inside of side i of q, goes on past a neighbouring side, as the edge
// of a shadow does. The paper's own edge ends there.
func crossesOut(v *image.Gray, q [4]Point, i int, l line, level float64) bool {
	sd, ok := sideOf(q, i)
	if !ok {
		return false
	}
	if l.dx*sd.ux+l.dy*sd.uy < 0 {
		l.dx, l.dy = -l.dx, -l.dy
	}
	// Up is to the inside of the side.
	nx, ny := -l.dy, l.dx
	if nx*sd.nx+ny*sd.ny < 0 {
		nx, ny = -nx, -ny
	}
	for e, dir := range [2]float64{-1, 1} {
		nb, ok := sideOf(q, (i+3+2*e)%4)
		if !ok {
			return false
		}
		p, ok := l.meet(line{nb.a.X, nb.a.Y, nb.ux, nb.uy})
		if !ok || (p.X-sd.a.X)*sd.nx+(p.Y-sd.a.Y)*sd.ny < 3 {
			continue // it leaves through side i
		}
		good, n := 0, 0
		for d := 6.0; d <= 28; d += 2 {
			c := Point{p.X + dir*d*l.dx, p.Y + dir*d*l.dy}
			most, seen := 0.0, false
			for o := -4.0; o <= 4; o++ {
				a := Point{c.X + (o+2)*nx, c.Y + (o+2)*ny}
				b := Point{c.X + (o-2)*nx, c.Y + (o-2)*ny}
				if inImage(v, a) && inImage(v, b) {
					most, seen = math.Max(most, levelAt(v, a)-levelAt(v, b)), true
				}
			}
			if seen {
				n++
				if most >= level {
					good++
				}
			}
		}
		if n >= 6 && 4*good >= 3*n {
			return true
		}
	}
	return false
}

// goesOn reports whether the edge along side i of s, with the median step
// contrast, goes on past one of its corners without a gap: it is then the
// edge of something else, or the outline ends short of the sheet's end.
func goesOn(g *image.Gray, s Sheet, i int, contrast float64) bool {
	sd, ok := sideOf(s.Corners, i)
	if !ok {
		return true
	}
	reach := sideReach(g)
	least := math.Max(edgeMinStep, contrast/3)
	const samples = 12
	// The first samples keep off the corner, which may be off by reach.
	from, to := 3*reach+6, math.Max(6*reach+12, 0.12*sd.length)
	for e := range 2 {
		if s.Cut[(i+3+2*e)%4] {
			continue
		}
		// past returns the step d pixels past the corner.
		past := func(d float64) (step float64, ok bool) {
			t := 1 + d/sd.length
			if e == 0 {
				t = -d / sd.length
			}
			p := sd.at(t)
			if !sd.probeFits(g, p, reach) {
				return 0, false
			}
			step, _, _, _ = sd.step(g, p, reach, 1)
			return step, true
		}
		good, n := 0, 0
		for k := range samples {
			if step, ok := past(from + (to-from)*float64(k)/(samples-1)); ok {
				n++
				if step >= least {
					good++
				}
			}
		}
		if n < samples/2 || 4*good < 3*n {
			continue
		}
		gap := 0
		for d := 1.0; d < from && gap < 4; d++ {
			if step, ok := past(d); ok && step < least {
				gap++
			} else {
				gap = 0
			}
		}
		if gap < 4 {
			return true
		}
	}
	return false
}

// splitAcross looks at splitRows rows of splitCols samples each, and at
// pastRows more outside the sheet at either end.
const splitRows, splitCols, pastRows = 24, 400, 4

// splitLevels holds the levels in the rows, NaN outside the photo.
type splitLevels [splitRows + 2*pastRows][splitCols]float64

// rowAt is where row j lies between two opposite sides, at 0 and 1. A
// third of the first splitRows rows is in the sheet's margin at either
// end. The others lie past the start and past the end by turns.
func rowAt(j int) float64 {
	if j >= splitRows {
		past := 0.03 + 0.015*float64((j-splitRows)/2)
		if j%2 == 0 {
			return -past
		}
		return 1 + past
	}
	switch k := float64(j % (splitRows / 3)); j / (splitRows / 3) {
	case 0:
		return 0.006 + 0.003*k
	case 1:
		return 0.1 + 0.8*k/(splitRows/3-1)
	default:
		return 0.994 - 0.003*k
	}
}

// splitAcross reports whether a dark gap or an edge (stepAcross) runs
// through s from one side to the opposite one. contrast holds the median
// step across each side, 0 for a side that is cut, and least is the
// smallest of the others. Drawings leave a margin, so ink does not do it;
// a fold is not as dark.
func splitAcross(g *image.Gray, s Sheet, contrast [4]float64, least float64) bool {
	// The paper beside a gap is looked for up to wide samples away.
	const across, along, wide = splitCols, splitRows, 50
	q := s.Corners
	for i := range 4 {
		if s.Cut[i] || s.Cut[(i+3)%4] || s.Cut == [4]bool{} {
			continue
		}
		// The photo's edge gives no direction for a gap: look along the
		// two sides that meet in corner i.
		a, p, b := q[(i+3)%4], q[i], q[(i+1)%4]
		q[(i+2)%4] = Point{a.X + b.X - p.X, a.Y + b.Y - p.Y}
		break
	}
	H := homographyRectToQuad(1, 1, q)
	level := math.Min(math.Max(contrast[0], contrast[2]), math.Max(contrast[1], contrast[3])) / 2
	for dir := range 2 {
		var rows splitLevels
		for j := range rows {
			v := rowAt(j)
			for i := range rows[j] {
				p := Point{(float64(i) + 0.5) / across, v}
				if dir == 1 {
					p.X, p.Y = p.Y, p.X
				}
				if p = applyH(H, p); inImage(g, p) {
					rows[j][i] = levelAt(g, p)
				} else {
					rows[j][i] = math.NaN()
				}
			}
		}
		// A gap at i: darker by level than the lighter of what is on
		// either side of it, in nearly every row.
		for i := 8; i < across-8; i++ {
			var gap, n [3]int
			for j := range along {
				r := &rows[j]
				v := math.Max(r[i], math.Min(r[i-1], r[i+1]))
				if !finite(v) {
					continue
				}
				n[3*j/along]++
				left, right := 0.0, 0.0
				for d := 2; d <= wide; d++ {
					// The darker of two samples: noise is no paper.
					if i > d {
						if v := math.Min(r[i-d], r[i-d-1]); v > left {
							left = v
						}
					}
					if i+d+1 < across {
						if v := math.Min(r[i+d], r[i+d+1]); v > right {
							right = v
						}
					}
				}
				if math.Min(left, right)-v >= level {
					gap[3*j/along]++
				}
			}
			all, seen := true, 0
			for k := range gap {
				all = all && 5*gap[k] >= 4*n[k]
				seen += n[k]
			}
			if all && seen > along/2 {
				return true
			}
		}
		if stepAcross(&rows, math.Max(edgeMinStep, least/3)) {
			return true
		}
	}
	return false
}

// stepAcross reports whether a step of level or more, up or down, runs
// through the sheet's rows along a line, which may be slanted, and ends
// with the sheet: the paper's own edge, with something else beside it in
// the outline.
func stepAcross(rows *splitLevels, level float64) bool {
	const lean = 100 // the most a line leans over the rows, in samples
	// steps[j][i] is the step at i in row j: the mean of wide samples after
	// it less that of as many before, leaving out gap either side.
	const gap, wide = 2, 5
	var steps splitLevels
	for j := range rows {
		r := &rows[j]
		for i := range r {
			steps[j][i] = math.NaN()
			if i < gap+wide || i+gap+wide > splitCols {
				continue
			}
			sum := 0.0
			for k := range wide {
				sum += r[i+gap+k] - r[i-gap-1-k]
			}
			steps[j][i] = sum / wide
		}
	}
	for top := range splitCols {
		for bottom := max(0, top-lean); bottom <= min(splitCols-1, top+lean); bottom += 2 {
			for _, sign := range [2]float64{1, -1} {
				if stepAlong(&steps, top, bottom, sign*level) {
					return true
				}
			}
		}
	}
	return false
}

// stepAlong reports whether steps are level or more (or less, if it is
// negative) in nearly all the sheet's rows along the line from sample top
// at the start to bottom at the end, but not outside the sheet: the edge of
// a shadow goes on over the desk.
func stepAlong(steps *splitLevels, top, bottom int, level float64) bool {
	sign := math.Copysign(1, level)
	at := func(j int) int { return top + int(math.Round(rowAt(j)*float64(bottom-top))) }
	seen := 0
	var miss [3]int
	for j := range splitRows {
		d := steps[j][at(j)]
		if math.IsNaN(d) {
			continue
		}
		seen++
		if d*sign < level*sign {
			if miss[3*j/splitRows]++; miss[3*j/splitRows] > 1 {
				return false
			}
		}
	}
	// A line may start in a corner of the outline, where nothing is seen.
	if seen < 2*splitRows/3 {
		return false
	}
	const near = 5 // how far off the line the edge may be outside
	var goes, n [2]int
	for j := splitRows; j < len(steps); j++ {
		i := at(j)
		most := math.Inf(-1)
		for k := max(0, i-near); k <= min(splitCols-1, i+near); k++ {
			if d := sign * steps[j][k]; d > most {
				most = d
			}
		}
		if math.IsInf(most, -1) {
			continue
		}
		n[j%2]++
		if most >= sign*level/2 {
			goes[j%2]++
		}
	}
	return n == [2]int{} || 4*goes[0] < 3*n[0] || 4*goes[1] < 3*n[1]
}
