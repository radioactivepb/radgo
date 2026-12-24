package docscan

import (
	"container/heap"
	"image"
	"math"
	"slices"
)

// This file finds a sheet by its straight sides. A slow fall-off of the
// light across the photo can leave the far side of the paper darker than
// the near side of the desk, and then no level separates them; the edges
// between them are still there. A Hough transform (Duda and Hart, 1972)
// in which each pixel votes only for lines square to its own gradient
// finds the strongest straight edges with their bright side towards the
// middle of the photo. Outlines are put together from them, best
// supported first, each side is moved onto the edge in the full-size
// photo, and the first outline that passes checkOutline wins.

const (
	// sideK is how many lines per side houghOutlines combines (besides
	// the photo's edge), and maxOutlines how many outlines it returns:
	// clutter can give hundreds of lines, and the work grows with the
	// fourth power of sideK.
	sideK, maxOutlines = 8, 24
	// sideCone is how far, in degrees, a side may be turned from the
	// photo's directions; sheets turned further are found by rolledSheet.
	sideCone = 40
	// edgeMinStep is the smallest step, in levels, accepted across an
	// edge: less than sideMinStep, for paper on a light desk.
	edgeMinStep = 6
)

// edgeSheet looks for a sheet whose sides run roughly along the photo's.
// small is g reduced by the factor f. Up to two sides may be the photo's
// edge.
func edgeSheet(g, small *image.Gray, f int) (Sheet, bool) {
	v := closeInk(small)
	for _, s := range houghOutlines(v) {
		s = refineOutline(v, s, 4)
		for i := range s.Corners {
			s.Corners[i].X *= float64(f)
			s.Corners[i].Y *= float64(f)
		}
		if !shapeOK(g, s) {
			continue
		}
		s = refineOutline(g, s, float64(2*f+2))
		if checkOutline(g, s, f) {
			return orderSheet(s), true
		}
	}
	return Sheet{}, false
}

// closeInk returns g with dark lines of up to 4 pixels closed away (they
// would give edges of their own) and lightly smoothed.
func closeInk(g *image.Gray) *image.Gray {
	return boxBlur(minFilter(maxFilter(g, 2), 2))
}

// maxFilter is a square max filter of radius r.
func maxFilter(g *image.Gray, r int) *image.Gray {
	inv := image.NewGray(g.Rect)
	for i, v := range g.Pix {
		inv.Pix[i] = 255 - v
	}
	inv = minFilter(inv, r)
	for i, v := range inv.Pix {
		inv.Pix[i] = 255 - v
	}
	return inv
}

// boxBlur averages each pixel with its eight neighbours.
func boxBlur(g *image.Gray) *image.Gray {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	out := image.NewGray(g.Rect)
	for y := range h {
		for x := range w {
			sum, n := 0, 0
			for j := max(0, y-1); j <= min(h-1, y+1); j++ {
				for i := max(0, x-1); i <= min(w-1, x+1); i++ {
					sum += int(g.Pix[j*w+i])
					n++
				}
			}
			out.Pix[y*w+x] = uint8((sum + n/2) / n)
		}
	}
	return out
}

// houghLine is a line x·cos(a) + y·sin(a) = -away, with x and y from the
// middle of the photo and a the direction towards it, and the votes for
// it. votes is 0 for the
// photo's edge.
type houghLine struct{ a, away, votes float64 }

// houghOutlines returns outlines in v (ink closed away), best supported
// first, at most maxOutlines: every combination of the strongest lines
// for each side (top, right, bottom, left), and of the photo's edge for
// one side or two neighbouring ones. Two edges that run across the whole
// photo are no sheet: boards, blinds and tables have them too.
func houghOutlines(v *image.Gray) []Sheet {
	w, h := v.Rect.Dx(), v.Rect.Dy()
	frame := [4]line{{0, 0, 1, 0}, {float64(w), 0, 0, 1}, {0, float64(h), 1, 0}, {0, 0, 0, 1}}
	found := houghLines(v)
	var sides [4][]houghLine
	for i, c := range found {
		sides[i] = append(c, houghLine{})
	}
	// The best maxOutlines so far, worst first.
	best := make(outlineHeap, 0, maxOutlines+1)
	for _, t := range sides[0] {
		for _, r := range sides[1] {
			for _, b := range sides[2] {
				for _, l := range sides[3] {
					o := outline{score: t.votes + r.votes + b.votes + l.votes}
					if len(best) == maxOutlines && o.score <= best[0].score {
						continue
					}
					var lines [4]line
					for i, c := range [4]houghLine{t, r, b, l} {
						if c.votes == 0 {
							o.Cut[i], lines[i] = true, frame[i]
							continue
						}
						sin, cos := math.Sincos(c.a)
						lines[i] = line{float64(w)/2 - cos*c.away, float64(h)/2 - sin*c.away, -sin, cos}
					}
					if o.Cut[0] && o.Cut[2] || o.Cut[1] && o.Cut[3] {
						continue
					}
					var ok bool
					if o.Corners, ok = joinSides(lines, [4]Point{}, math.Inf(1)); !ok {
						continue
					}
					heap.Push(&best, o)
					if len(best) > maxOutlines {
						heap.Pop(&best)
					}
				}
			}
		}
	}
	out := make([]Sheet, len(best))
	for i := len(best) - 1; i >= 0; i-- {
		out[i] = heap.Pop(&best).(outline).Sheet
	}
	return out
}

// outline is a possible sheet with the votes for its sides.
type outline struct {
	Sheet
	score float64
}

// outlineHeap is a heap (container/heap) with the lowest score on top.
type outlineHeap []outline

func (h outlineHeap) Len() int           { return len(h) }
func (h outlineHeap) Less(i, j int) bool { return h[i].score < h[j].score }
func (h outlineHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *outlineHeap) Push(x any)        { *h = append(*h, x.(outline)) }
func (h *outlineHeap) Pop() any {
	old := *h
	x := old[len(old)-1]
	*h = old[:len(old)-1]
	return x
}

// houghLines returns, for each side of a sheet around the middle of v
// (top, right, bottom, left), up to sideK lines with the most votes, best
// first.
func houghLines(v *image.Gray) [4][]houghLine {
	const na = 360 // directions, 1° apart
	w, h := v.Rect.Dx(), v.Rect.Dy()
	var sin, cos [na]float64
	for a := range na {
		sin[a], cos[a] = math.Sincos(float64(a) * math.Pi / 180)
	}
	// The gradient points from dark to bright: into the sheet at its edge.
	grad := func(x, y int) (gx, gy float64) {
		at := func(dx, dy int) int { return int(v.Pix[(y+dy)*w+x+dx]) }
		a, b, c, d := at(-1, -1), at(1, -1), at(-1, 1), at(1, 1)
		return float64(b+d-a-c+2*(at(1, 0)-at(-1, 0))) / 8, float64(c+d-a-b+2*(at(0, 1)-at(0, -1))) / 8
	}
	// Edges must stand out from the photo's usual gradient, noise mostly:
	// hist counts the gradients in eighths of a level.
	var hist [2048]int
	n := 0
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			hist[min(int(8*math.Hypot(grad(x, y))), len(hist)-1)]++
			n++
		}
	}
	median := 0
	for acc := 0; median < len(hist)-1; median++ {
		if acc += hist[median]; 2*acc >= n {
			break
		}
	}
	least := math.Max(1.5, 3*float64(median)/8)

	// Distances are measured from the middle of the photo: an edge that
	// passes it then votes for about the same distance in all directions
	// close to its own, and makes one peak, not several.
	nr := int(math.Hypot(float64(w), float64(h))/2) + 3
	votes := make([]float32, na*nr)
	count := make([]int32, na*nr) // votes without their weight: the edge's length
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			gx, gy := grad(x, y)
			m := math.Hypot(gx, gy)
			px, py := float64(x)+0.5-float64(w)/2, float64(y)+0.5-float64(h)/2
			if m < least || gx*px+gy*py >= 0 {
				continue
			}
			a0 := int(math.Round(math.Atan2(gy, gx)*180/math.Pi)) + na
			for a := a0 - 2; a <= a0+2; a++ {
				away := int(math.Round(-px*cos[a%na] - py*sin[a%na]))
				if away < 0 {
					continue
				}
				i := a%na*nr + away
				votes[i] += float32(math.Min(m, 40))
				count[i]++
			}
		}
	}

	// A line must have edge pixels for a fifth of the photo's shorter side
	// in its bin and the two beside it.
	minLen := int32(max(1, min(w, h)/5))
	// peak reports whether a bin is the highest in a window of 5° by 7
	// pixels. Of equal ones the first counts.
	peak := func(a, r int) bool {
		at := votes[a*nr+r]
		for da := -2; da <= 2; da++ {
			for dr := -3; dr <= 3; dr++ {
				if r+dr < 0 || r+dr >= nr {
					continue
				}
				o := votes[(a+da+na)%na*nr+r+dr]
				if o > at || o == at && (da < 0 || da == 0 && dr < 0) {
					return false
				}
			}
		}
		return true
	}
	var out [4][]houghLine
	for i, mid := range [4]int{90, 180, 270, 360} {
		var c []houghLine
		for a := mid - sideCone; a <= mid+sideCone; a++ {
			b := a % na
			for r := 1; r < nr-1; r++ {
				k := b*nr + r
				if count[k-1]+count[k]+count[k+1] >= minLen && peak(b, r) {
					c = append(c, houghLine{float64(b) * math.Pi / 180, float64(r), float64(votes[k])})
				}
			}
		}
		slices.SortStableFunc(c, func(p, q houghLine) int {
			switch {
			case p.votes > q.votes:
				return -1
			case p.votes < q.votes:
				return 1
			}
			return 0
		})
		out[i] = c[:min(len(c), sideK)]
	}
	return out
}

// refineOutline moves each side of s that is not cut onto the strongest
// step within reach pixels in g and joins them again. A side with too few
// clear steps stays where it is.
func refineOutline(g *image.Gray, s Sheet, reach float64) Sheet {
	var lines [4]line
	for i := range lines {
		sd, ok := sideOf(s.Corners, i)
		if !ok {
			return s
		}
		lines[i] = line{sd.a.X, sd.a.Y, sd.ux, sd.uy}
		if s.Cut[i] {
			continue
		}
		pts := sd.edgePoints(g, reach, 4)
		if len(pts) < edgeSamples/3 {
			continue
		}
		l := fitLine(pts)
		// Fit again without the points that are far off: ink, clutter.
		off := make([]float64, len(pts))
		for k, p := range pts {
			off[k] = l.away(p)
		}
		slices.Sort(off)
		limit := math.Max(2, 2*off[len(off)/2])
		near := pts[:0]
		for _, p := range pts {
			if l.away(p) <= limit {
				near = append(near, p)
			}
		}
		if len(near) >= edgeSamples/3 {
			l = fitLine(near)
		}
		lines[i] = l
	}
	if q, ok := joinSides(lines, s.Corners, 4*reach); ok {
		s.Corners = q
	}
	return s
}

// orderSheet turns s so that it starts with its top-left corner, as
// orderQuad does.
func orderSheet(s Sheet) Sheet {
	q := orderQuad(s.Corners)
	k := max(0, slices.Index(s.Corners[:], q[0]))
	var out Sheet
	for i := range 4 {
		out.Corners[i], out.Cut[i] = s.Corners[(k+i)%4], s.Cut[(k+i)%4]
	}
	return out
}

// shapeOK reports whether s can be a sheet in the photo g: 15% of it or
// more, corners of 35° to 145° in clockwise order and none far outside,
// and no side under a quarter of the opposite one.
func shapeOK(g *image.Gray, s Sheet) bool {
	w, h := float64(g.Rect.Dx()), float64(g.Rect.Dy())
	q := s.Corners
	if a := polyArea(q[:]); !(a >= 0.15*w*h && a <= w*h) {
		return false
	}
	for i, p := range q {
		a, b := q[(i+3)%4], q[(i+1)%4]
		if 4*dist(p, b) < dist(q[(i+2)%4], a) {
			return false
		}
		c := cross(p, b, a)
		if !(c > 0) || c < math.Sin(35*math.Pi/180)*dist(p, a)*dist(p, b) {
			return false
		}
		if p.X < -0.1*w || p.Y < -0.1*h || p.X > 1.1*w || p.Y > 1.1*h {
			return false
		}
	}
	return true
}

// checkOutline is checkSides for outlines put together from lines, which
// need stronger proof than those of a bright region: lines cross
// anywhere, and an outline can be made of the sides of different things.
// Every side that is not cut must
//
//   - follow a dark-to-bright step over most of its length, and near a
//     side that is cut up to the photo's edge;
//   - stand out from the steps beside it, which on cloth, wood or
//     gravel are as large;
//   - have something darker than the paper beyond it, not just a dark
//     line: a drawing's border is no sheet.
//
// And the outline must be of one thing: no gap may run through it from
// side to side, as between two sheets or the panes of a window.
func checkOutline(g *image.Gray, s Sheet, f int) bool {
	if !shapeOK(g, s) {
		return false
	}
	reach := sideReach(g)
	const samples = 40
	var steps, beside [samples]float64
	var contrast [4]float64
	for i := range 4 {
		if s.Cut[i] {
			continue
		}
		sd, ok := sideOf(s.Corners, i)
		if !ok {
			return false
		}
		good, n, dark := 0, 0, 0
		// near counts the samples in the last sixth before a cut side.
		var near, nearGood int
		for k := range samples {
			t := 0.03 + 0.94*float64(k)/(samples-1)
			p := sd.at(t)
			if !sd.probeFits(g, p, reach) {
				continue
			}
			step, in, out, _ := sd.step(g, p, reach, 1)
			steps[n] = in - out
			n++
			isGood := step >= edgeMinStep
			if t < 1./6 && s.Cut[(i+3)%4] || t > 5./6 && s.Cut[(i+1)%4] {
				near++
				if isGood {
					nearGood++
				}
			}
			if !isGood {
				continue
			}
			good++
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
		}
		if 2*n < samples || float64(good) < 0.7*float64(n) || 2*dark < good || 2*nearGood < near {
			return false
		}
		slices.Sort(steps[:n])
		contrast[i] = steps[n/2]
		// The same along lines beside the side, on the quietest of them:
		// the paper may have ink and the desk a pattern, but not both.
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
		if contrast[i] < 2*quiet {
			return false
		}
	}
	return !splitAcross(g, s, contrast)
}

// splitAcross reports whether a dark gap runs through s from one side to
// the opposite one. contrast holds the median step across each side, 0
// for a side that is cut. Drawings leave a margin, so ink does not do it;
// a fold is not as dark.
func splitAcross(g *image.Gray, s Sheet, contrast [4]float64) bool {
	// Each of along rows across the sheet has across samples; a third of
	// the rows is in the margin at either end. The paper beside a gap is
	// looked for up to wide samples away.
	const across, along, wide = 400, 24, 50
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
		var rows [along][across]float64
		for j := range rows {
			v := 0.0
			switch k := float64(j % (along / 3)); j / (along / 3) {
			case 0:
				v = 0.006 + 0.003*k
			case 1:
				v = 0.1 + 0.8*k/(along/3-1)
			case 2:
				v = 0.994 - 0.003*k
			}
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
			for j := range rows {
				r := &rows[j]
				v := math.Max(r[i], math.Max(r[i-1], r[i+1]))
				if !finite(v) {
					continue
				}
				n[3*j/along]++
				left, right := 0.0, 0.0
				for d := 2; d <= wide; d++ {
					if i >= d && r[i-d] > left {
						left = r[i-d]
					}
					if i+d < across && r[i+d] > right {
						right = r[i+d]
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
	}
	return false
}

// onEdges returns how well the sides of q, as far as they lie in g, are
// on edges that are darker outside, 0 to 1: the nearer, the better. It
// looks nearly up to the corners, where an outline with a wrong one is
// farthest from the paper's edges.
func onEdges(g *image.Gray, q [4]Point) float64 {
	reach := sideReach(g)
	const samples = 100
	good, n := 0.0, 0
	for i := range 4 {
		sd, ok := sideOf(q, i)
		if !ok {
			return 0
		}
		for k := range samples {
			p := sd.at(0.02 + 0.96*(float64(k)+0.5)/samples)
			if !sd.probeFits(g, p, reach) {
				continue
			}
			n++
			if step, _, _, off := sd.step(g, p, reach, 0.5); step >= edgeMinStep {
				good += 1 - off/(reach+1)
			}
		}
	}
	if n == 0 {
		return 0
	}
	return good / float64(n)
}
