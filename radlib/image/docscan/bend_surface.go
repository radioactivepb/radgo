package docscan

import (
	"math"
)

// Bent paper as a surface.
//
// A spot of paper that lies z over the plane of the sheet's corners is seen
// by a camera H over that plane moved away from the point under the camera,
// the foot, by the share k = z/(H-z) of its distance from there; on the
// flat image, where it is seen at p, that is (z/H)(p-foot). So a bend of the
// paper is one number at each place, not two: the same height moves level
// lines up or down and upright ones to the side. A lens that bends straight
// lines moves things from the middle of the photo by the square of the
// distance from there, one number more for the whole sheet.
//
// So one smooth field of k, together with the homography that puts the
// corners right (on bent paper they do not lie in one plane, and are found
// to within a few pixels only), is fitted to all that is known to be
// straight at once: the four sides of the paper, whose place is known too,
// and the long strokes, whose place is not. Strokes that lean little are
// taken as level or upright, which fixes how the bend goes on between them.
//
// Measured on seven photos of an 11x17 print against its CAD
// drawing: with the best k everything lies within 0.05 to 0.25 mm at the
// median, and 0.8 mm on a sheet folded 12 mm high; fields for x and y
// apart, and only from strokes, leave the spacing of parallel lines open.
const (
	// surfaceCells is how many cells the field of k has along the longer
	// side.
	surfaceCells = 48
	// What it costs, next to a point of a stroke lying a thousandth of the
	// longer side off its line, to bend the field, for k to be other than
	// nothing, and to move the corners.
	surfaceStiff  = 0.15
	surfaceKeep   = 1e-6
	surfaceCorner = 1e-4
	// surfaceLoose is that for the corners when a side of the paper is
	// missing, which would hold them.
	surfaceLoose = 3.0
	// surfaceLens is what it costs for the lens to bend lines.
	surfaceLens = 1e-3
	// surfaceNoise is how far a point may lie off its line, as a share of
	// the longer side.
	surfaceNoise = 0.0008
	// surfaceRounds is how often the strokes are weighed again by how well
	// they fit. In the first the paper's sides count alone, so a stroke
	// that is drawn bent has to agree with them, or with strokes that do.
	surfaceRounds = 8
	// surfaceLevel is how much a stroke taken as level resists leaning, for
	// each 40 of its points. The lean of bent paper comes with its bends and
	// is largest at the sides, so a stroke that leans more than leanFar of
	// the steepest stretch, leanOver of the length, of the sides beside it
	// is drawn so. Below that it counts the less the more it leans: half at
	// leanFirst of the steepest in the first rounds, and at leanEnd in the
	// last.
	surfaceLevel = 9e4
	leanOver     = 0.15
	leanFar      = 0.8
	leanFirst    = 0.3
	leanEnd      = 0.15 * math.Pi / 180
	leanLess     = 0.6 // from round to round
	// leanDrawn is the most a stroke may lean and be held level in the
	// careful fit, and sidesWorse how much further off the sides may lie in
	// the other than in that. Lines drawn half a degree off level can be
	// made level only by bending the surface away from the sides (1.4 to 1.8
	// times as far off); level ones on paper folded high (1.0) cannot be
	// told by their lean alone.
	leanDrawn  = 0.4 * math.Pi / 180
	sidesWorse = 1.2
	// explained is over how much of its length a frame along the side of the
	// paper must bend as the surface does. A dimple or a tear in the edge of the paper leaves the
	// frame beside it more bent there than the edge says; an arch or a
	// gable is off the nearest line for more of its length.
	explained = 0.65
	// surfaceStrokes is the most strokes along each axis, the longest.
	surfaceStrokes = 120
	// surfaceMaxShift is the most it may move anything, as a share of the
	// longer side: 17 mm on 11x17. Paper that is folded 12 mm high takes
	// 2.8%.
	surfaceMaxShift = 0.04
	// surfaceSqueeze is the most it may stretch or squeeze the sheet, but
	// for surfaceSteep of it (a dog-ear, where nothing is drawn), and that
	// at most twice as much.
	surfaceSqueeze = 0.25
	surfaceSteep   = 0.02
)

// surface is the bend of a sheet: k at the nodes of a grid, the eight terms
// of a homography near none, and the lens's, in thousandths of the longer
// side.
type surface struct {
	w, h, long float64
	foot       Point // the point under the camera, in flat pixels
	mid        Point // what the middle of the photo shows
	k          field // along x, across y
	all        [surfaceWhole]float64
}

// surfaceWhole is how many unknowns a surface has for the whole sheet.
const surfaceWhole = 9

// straightLine is a line that is straight on the paper: a stroke, or a side
// of the paper, which also is at a known place.
type straightLine struct {
	longLine
	vert bool
	side bool
	at   float64
	// frame: a stroke along a side of the paper, as a frame runs.
	frame bool
	bow   float64 // as it lies on the plane image
	// drawn is set as long as it bends otherwise than the surface does: a
	// stroke that is drawn bent, which says nothing about the paper.
	drawn bool
	// The points' weights, the lean of the whole and how much it is held
	// level.
	w         []float64
	lean, lvl float64
	most      float64 // that the paper's sides beside it lean
}

// steepest is the most a stretch of l, leanOver of its length, leans from
// the whole of it, in radians.
func (l *longLine) steepest() float64 {
	_, lean := bow(*l)
	most := 0.0
	for i, j := 0, 0; j < len(l.t); j++ {
		if l.t[j]-l.t[i] < leanOver*l.len {
			continue
		}
		most = math.Max(most, math.Abs((l.c[j]-l.c[i])/(l.t[j]-l.t[i])-lean))
		i++
	}
	return most
}

// footOf returns the point under the camera on a flat image of w×h pixels
// that H maps to a photo of pw×ph pixels, taken with a focal length of f
// pixels. It is the middle of the sheet when that makes no sense.
func footOf(H [9]float64, w, h, pw, ph, f float64) Point {
	mid := Point{w / 2, h / 2}
	// The columns of K^-1 H are the axes of the sheet and its corner, as
	// the camera sees them.
	var c [3][3]float64
	for i := range 3 {
		x, y, z := H[i], H[3+i], H[6+i]
		c[i] = [3]float64{(x - pw/2*z) / f, (y - ph/2*z) / f, z}
	}
	dot := func(a, b [3]float64) float64 {
		return a[0]*b[0] + a[1]*b[1] + a[2]*b[2]
	}
	// The foot is where the line from there to the camera is square to both
	// axes.
	xx, xy, yy := dot(c[0], c[0]), dot(c[0], c[1]), dot(c[1], c[1])
	xt, yt := -dot(c[0], c[2]), -dot(c[1], c[2])
	det := xx*yy - xy*xy
	p := Point{(xt*yy - yt*xy) / det, (yt*xx - xt*xy) / det}
	if !finite(p.X) || !finite(p.Y) || math.Abs(p.X-w/2) > 1.5*w || math.Abs(p.Y-h/2) > 1.5*h {
		return mid
	}
	return p
}

// terms returns what the point p of a line, vertical or not, is moved by
// across the line, for each of the unknowns at a time: those of the nodes
// after node, as field.at gives them, and those for the whole sheet.
func (s *surface) terms(p Point, vert bool) (node int, k [4]float64, all [surfaceWhole]float64) {
	node, k = s.k.at(p.X, p.Y)
	x, y := (p.X-s.w/2)/s.long, (p.Y-s.h/2)/s.long
	u, v := (p.X-s.mid.X)/s.long, (p.Y-s.mid.Y)/s.long
	rr := u*u + v*v
	r := (p.Y - s.foot.Y) / s.long
	if vert {
		r = (p.X - s.foot.X) / s.long
		all = [surfaceWhole]float64{1, x, y, 0, 0, 0, x * x, x * y, u * rr}
	} else {
		all = [surfaceWhole]float64{0, 0, 0, 1, x, y, x * y, y * y, v * rr}
	}
	for i := range k {
		k[i] *= r
	}
	return node, k, all
}

// moved returns how far the point p of the plane image lies across from
// where it is on flat paper, in pixels.
func (s *surface) moved(p Point, vert bool) float64 {
	n, k, all := s.terms(p, vert)
	v := k[0]*s.k.v[n] + k[1]*s.k.v[n+1] + k[2]*s.k.v[n+s.k.nt] + k[3]*s.k.v[n+s.k.nt+1]
	for i, h := range all {
		v += h * s.all[i]
	}
	return v * s.long / 1000
}

// point is the place of point i of l.
func (l *straightLine) point(i int) Point {
	if l.vert {
		return Point{l.c[i], l.t[i]}
	}
	return Point{l.t[i], l.c[i]}
}

// flat returns l as it lies when the surface is made flat.
func (s *surface) flat(l *straightLine) longLine {
	o := longLine{l.t, make([]float64, len(l.c)), l.len}
	for i, c := range l.c {
		o.c[i] = c - s.moved(l.point(i), l.vert)
	}
	return o
}

// weigh sets the weights of l's points by how far they are off it on the
// surface as found so far (Cauchy), and its lean.
func (s *surface) weigh(l *straightLine) {
	noise := surfaceNoise * s.long
	o := s.flat(l)
	if l.side {
		for i, c := range o.c {
			e := (c - l.at) / noise
			l.w[i] = 1 / (1 + e*e)
		}
		return
	}
	for i := range l.w {
		l.w[i] = 1
	}
	for range 3 {
		b := throughPoints(o.t, o.c, l.w)
		l.lean = b.b
		for i, t := range o.t {
			e := (o.c[i] - b.a - b.b*(t-b.m)) / noise
			l.w[i] = 1 / (1 + e*e)
		}
	}
}

// within is the share of l's points that lie within so many times
// surfaceNoise of it.
func (l *straightLine) within(times float64) float64 {
	n, least := 0, 1/(1+times*times)
	for _, w := range l.w {
		if w >= least {
			n++
		}
	}
	return float64(n) / float64(len(l.w))
}

// solve fits s to the lines, whose weights it sets, and reports whether
// there was a solution. A stroke that is bent by more than least counts from
// the round on in which the surface found without it explains its bend but
// for least, or for a frame most of its length. One that is about straight
// always counts: it speaks against a bend there. When careful, only strokes
// up to leanDrawn off level are held so.
func (s *surface) solve(ls []*straightLine, least float64, careful bool) bool {
	sides := 0
	free := 0
	for _, l := range ls {
		l.w, l.lvl = make([]float64, len(l.t)), 0
		if l.side {
			sides++
			for i := range l.w {
				l.w[i] = 1
			}
		} else {
			free++
			l.drawn = l.bow > least
		}
	}
	corner := surfaceCorner
	if sides < 4 {
		corner = surfaceLoose
	}
	nk := len(s.k.v)
	n := nk + surfaceWhole + 2*free
	A := newSkyline(n)
	b := make([]float64, n)
	unit := s.long / 1000
	for round := range surfaceRounds {
		if round > 0 {
			less := math.Pow(leanLess, math.Max(0, float64(round-2)))
			for _, l := range ls {
				s.weigh(l)
				if l.drawn {
					b, _ := bow(s.flat(l))
					l.drawn = b > least && !(l.frame && l.within(least/2/(surfaceNoise*s.long)) >= explained)
				}
				if !l.side && round > 1 {
					l.lvl = 0
					first := math.Max(leanEnd, leanFirst*l.most)
					far, tol := leanFar/leanFirst*first, math.Max(leanEnd, first*less)
					if careful {
						far, tol = leanDrawn, leanEnd
					}
					if math.Abs(l.lean) < far {
						e := l.lean / tol
						e = 1 + e*e
						l.lvl = float64(len(l.t)) / 40 / (e * e)
					}
				}
			}
		}
		A.clear()
		clear(b)
		const own = 4 + surfaceWhole // where a stroke's place and lean come
		var at [own + 2]int
		var v [own + 2]float64
		next := nk + surfaceWhole
		for _, l := range ls {
			count := own
			if !l.side {
				at[own], at[own+1] = next, next+1
				next += 2
				count = own + 2
				A.add(at[own], at[own], 1e-9)
				A.add(at[own+1], at[own+1], 1e-6+surfaceLevel*(l.lvl*l.lvl))
			}
			if l.drawn || round == 0 && !l.side {
				continue
			}
			m := (l.t[0] + l.t[len(l.t)-1]) / 2
			for i, w := range l.w {
				if w < 1e-6 {
					continue
				}
				nd, k, all := s.terms(l.point(i), l.vert)
				at[0], at[1], at[2], at[3] = nd, nd+1, nd+s.k.nt, nd+s.k.nt+1
				copy(v[:], k[:])
				for j, h := range all {
					at[4+j], v[4+j] = nk+j, h
				}
				v[own], v[own+1] = 1, (l.t[i]-m)/s.long
				y := (l.c[i] - l.at) / unit
				for p := range count {
					if v[p] == 0 {
						continue
					}
					wv := w * v[p]
					b[at[p]] += wv * y
					for q := range p + 1 {
						if v[q] != 0 {
							A.add(at[p], at[q], wv*v[q])
						}
					}
				}
			}
		}
		s.k.bending(A, surfaceStiff*surfaceStiff)
		for i := range nk {
			A.add(i, i, surfaceKeep)
		}
		for i := range surfaceWhole - 1 {
			A.add(nk+i, nk+i, corner)
		}
		A.add(nk+surfaceWhole-1, nk+surfaceWhole-1, surfaceLens)
		if !A.solve(b) {
			return false
		}
		for _, v := range b {
			if !finite(v) {
				return false
			}
		}
		copy(s.k.v, b)
		copy(s.all[:], b[nk:])
	}
	for _, l := range ls {
		s.weigh(l)
	}
	return true
}

// fit solves s twice, holding strokes level that lean as much as the sides of
// the paper do, and only those that hardly lean, and keeps the first unless
// the sides fit clearly worse by it.
func (s *surface) fit(ls []*straightLine, least float64) bool {
	if !s.solve(ls, least, true) {
		return false
	}
	off := s.sidesOff(ls)
	if s.solve(ls, least, false) && s.sidesOff(ls) <= sidesWorse*off {
		return true
	}
	return s.solve(ls, least, true)
}

// sidesOff is how far off their places the sides of the paper lie by s, in
// thousandths of the longer side, no point by more than 3.
func (s *surface) sidesOff(ls []*straightLine) float64 {
	sum, n := 0.0, 0
	for _, l := range ls {
		if !l.side {
			continue
		}
		for _, c := range s.flat(l).c {
			sum += math.Min(math.Abs(c-l.at)/s.long*1000, 3)
			n++
		}
	}
	return sum / float64(max(n, 1))
}

// bend returns the correction that makes the surface flat.
func (s *surface) bend() *bend {
	size := s.long / 128
	b := &bend{size: size, cols: int(math.Ceil(s.w/size)) + 1, rows: int(math.Ceil(s.h/size)) + 1}
	b.x, b.y = make([]float64, b.cols*b.rows), make([]float64, b.cols*b.rows)
	for j := range b.rows {
		for i := range b.cols {
			q := Point{float64(i) * size, float64(j) * size}
			dx, dy := 0.0, 0.0
			for range 12 {
				p := Point{q.X + dx, q.Y + dy}
				dx, dy = s.moved(p, true), s.moved(p, false)
			}
			b.x[j*b.cols+i], b.y[j*b.cols+i] = dx, dy
		}
	}
	return b
}

// newSurface returns the surface of flat paper w×h pixels large, seen from
// over its middle.
func newSurface(w, h float64) *surface {
	s := &surface{w: w, h: h, long: math.Max(w, h), foot: Point{w / 2, h / 2}, mid: Point{w / 2, h / 2}}
	nt := max(3, int(math.Ceil(w/s.long*surfaceCells))+1)
	nc := max(3, int(math.Ceil(h/s.long*surfaceCells))+1)
	s.k = field{nt: nt, nc: nc, gt: w / float64(nt-1), gc: h / float64(nc-1), v: make([]float64, nt*nc)}
	return s
}
