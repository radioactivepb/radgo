package docscan

import (
	"image"
	"math"
	"slices"
)

// Measuring the paper's own outline. Paper is cut straight, so
// an outline that bows in the photo shows that the paper does, whatever
// is drawn on it.
const (
	// edgeBins is at how many places along a side its edge is looked for.
	edgeBins = 200
	// edgeReach is how far to both sides of the straight line between the
	// corners it is looked for, as a share of the longer side: 8.6 mm on
	// 11x17. A fold 12 mm high moves it by 5. Farther out lies more that is
	// not the desk.
	edgeReach = 0.02
	// edgeStep is the least step in level from the desk to the paper.
	edgeStep = 20.0
	// edgeClear is how many times the spread of the desk's level (the
	// middle half of it) the step must be, or glare on a rough desk is
	// taken for paper.
	edgeClear = 4.0
	// edgeShare is at what share of the places the edge must be found,
	// and lie as edgeRough says. Glare on the desk or a pen across the
	// edge may hide the rest.
	edgeShare = 0.5
	// edgeRough: a place counts when its edge lies within this share of
	// the longer side of the middle one of the places around it. Paper
	// bends slowly; what jumps is clutter, a shadow or a torn edge.
	edgeRough = 0.0012
	// edgeAround is how many places to each side those are.
	edgeAround = 4
	// edgeLean is the most the edge leans over a gap in it.
	edgeLean = 0.04
)

// followSides follows the four sides of the sheet with corners q (clockwise
// from top-left, in g's pixels) in the photo g and returns each as it
// lies on the flat image, by toFlat: top, right, bottom, left. A side
// that cannot be followed half the way is left empty: no step from a dark
// desk to light paper, a hidden or torn edge, one that runs out of the
// photo.
func followSides(g *image.Gray, q [4]Point, toFlat func(Point) (Point, bool)) (sides [4]longLine) {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	long := 0.0
	for i := range 4 {
		long = math.Max(long, dist(q[i], q[(i+1)%4]))
	}
	reach := int(math.Ceil(edgeReach * long))
	if !finite(long) || long < 200 || reach > 1000 {
		return sides
	}
	least := reach / 4 // of desk that must show
	prof := make([]float64, 2*reach+1)
	sorted := make([]float64, 0, 2*reach+1)
	for i := range 4 {
		a, b := q[i], q[(i+1)%4]
		L := dist(a, b)
		if !(L >= 100) {
			continue
		}
		ux, uy := (b.X-a.X)/L, (b.Y-a.Y)/L
		nx, ny := -uy, ux // into the sheet
		wide := int(math.Max(1, L/edgeBins/2))
		at := make([]float64, edgeBins) // where the edge is, inwards; NaN for nowhere
		for k := range at {
			at[k] = math.NaN()
			t := (float64(k) + 0.5) / edgeBins * L
			if k < 2 || k >= edgeBins-2 {
				continue // round and dog-eared corners
			}
			// From the paper outwards, as far as the photo goes.
			from := len(prof)
			for j := len(prof) - 1; j >= 0; j-- {
				d, inside := float64(j-reach), true
				s := 0.0
				for m := -wide; m <= wide; m++ {
					e := t + float64(m)
					x, y := math.Floor(a.X+ux*e+nx*d), math.Floor(a.Y+uy*e+ny*d)
					if !(x >= 0 && y >= 0 && x < float64(w) && y < float64(h)) {
						inside = false
						break
					}
					s += float64(g.Pix[int(y)*g.Stride+int(x)])
				}
				if !inside {
					break
				}
				prof[j] = s / float64(2*wide+1)
				from = j
			}
			if from <= reach-least {
				at[k] = float64(from) + firstStep(prof[from:], reach-from, sorted)
			}
		}
		sides[i] = smoothEdge(at, edgeRough*long, func(k int, d float64) (float64, float64, bool) {
			t := (float64(k) + 0.5) / edgeBins * L
			d -= float64(reach)
			p, ok := toFlat(Point{a.X + ux*t + nx*d, a.Y + uy*t + ny*d})
			if i%2 == 1 {
				p.X, p.Y = p.Y, p.X
			}
			return p.X, p.Y, ok
		})
		if i >= 2 { // the bottom and the left were followed backwards
			slices.Reverse(sides[i].t)
			slices.Reverse(sides[i].c)
		}
	}
	return sides
}

// firstStep returns where p, a profile from the desk into the paper whose
// edge is about at mid, first rises to halfway from the level of the desk to that of the
// paper, or NaN where there is no clear step.
func firstStep(p []float64, mid int, buf []float64) float64 {
	level := func(p []float64, share float64) float64 {
		buf = append(buf[:0], p...)
		slices.Sort(buf)
		return buf[int(share*float64(len(buf)-1))]
	}
	out := p[:max(1, mid/2)]
	desk, paper := level(out, 0.5), level(p[mid:], 0.75)
	if paper-desk < math.Max(edgeStep, edgeClear*(level(out, 0.75)-level(out, 0.25))) {
		return math.NaN()
	}
	half := (desk + paper) / 2
	for i := 1; i < len(p); i++ {
		if p[i] >= half {
			if p[i-1] >= half {
				return math.NaN() // light from the start
			}
			return float64(i-1) + (half-p[i-1])/(p[i]-p[i-1]) + 0.5
		}
	}
	return math.NaN()
}

// smoothEdge turns the places at of an edge into a line of the middle
// ones of those around each, and drops places more than rough from it. It
// is empty when too few are left.
func smoothEdge(at []float64, rough float64, place func(k int, d float64) (t, c float64, ok bool)) (s longLine) {
	var near []float64
	for k, d := range at {
		near = near[:0]
		for j := max(0, k-edgeAround); j <= min(len(at)-1, k+edgeAround); j++ {
			if !math.IsNaN(at[j]) {
				near = append(near, at[j])
			}
		}
		if len(near) <= edgeAround {
			continue
		}
		m := middleOf(near)
		if math.Abs(d-m) <= rough { // false for NaN
			if t, c, ok := place(k, m); ok {
				s.t, s.c = append(s.t, t), append(s.c, c)
			}
		}
	}
	s.connect(rough)
	if float64(len(s.t)) < edgeShare*float64(len(at)) {
		return longLine{}
	}
	s.len = math.Abs(s.t[len(s.t)-1] - s.t[0])
	return s
}

// connect leaves of the edge s its longest stretch without a jump, and what
// goes on from there: several places in a row on a clip, a stain or the
// shadow of a corner are smooth by themselves, and would pass for a bend.
func (s *longLine) connect(rough float64) {
	near := func(i, j int) bool {
		return math.Abs(s.c[i]-s.c[j]) <= math.Min(rough+edgeLean*math.Abs(s.t[i]-s.t[j]), 2.5*rough)
	}
	from, to := 0, 0
	for i, a := 1, 0; i <= len(s.t); i++ {
		if i == len(s.t) || !near(i-1, i) {
			if i-a > to-from {
				from, to = a, i
			}
			a = i
		}
	}
	if to == 0 {
		return
	}
	keep := make([]bool, len(s.t))
	for i := from; i < to; i++ {
		keep[i] = true
	}
	for i, last := to, to-1; i < len(s.t); i++ {
		if near(last, i) {
			keep[i], last = true, i
		}
	}
	for i, last := from-1, from; i >= 0; i-- {
		if near(last, i) {
			keep[i], last = true, i
		}
	}
	n := 0
	for i, k := range keep {
		if k {
			s.t[n], s.c[n] = s.t[i], s.c[i]
			n++
		}
	}
	s.t, s.c = s.t[:n], s.c[:n]
}

// middleOf returns the median of v, which it sorts.
func middleOf(v []float64) float64 {
	slices.Sort(v)
	return v[len(v)/2]
}

// at returns the middle of the edge s at t, and false where it was not
// found near there.
func (s *longLine) at(t float64) (float64, bool) {
	i, _ := slices.BinarySearch(s.t, t)
	if i == 0 || i == len(s.t) {
		return 0, false
	}
	t0, t1 := s.t[i-1], s.t[i]
	if n := float64(len(s.t)); t1-t0 > 6*s.len/n || !(t1 > t0) {
		return 0, false
	}
	return s.c[i-1] + (s.c[i]-s.c[i-1])*((t-t0)/(t1-t0)), true
}

// liesOn reports whether the middle of s is within near of the edge: ink
// there is the edge itself, or its shadow.
func (s *longLine) liesOn(edge *longLine, near float64) bool {
	i := len(s.t) / 2
	c, ok := edge.at(s.t[i])
	return ok && math.Abs(s.c[i]-c) <= near
}
