package docscan

import (
	"image"
	"math"
	"slices"
)

// This file corrects folds and curl in the paper, which one plane for the
// whole sheet cannot: it follows the edges of the paper and the long
// strokes that run near horizontal and vertical, finds the surface that
// makes them straight (bend_surface.go), and tells whether that is to be
// believed. A sheet straightened by mistake is worse than one left bent, so
// the paper's own edge has to show the bend, and what is drawn has to agree.

// When paper is taken as bent.
const (
	// bowSW: a stroke is bent when it leaves its straight line by more
	// than this many stroke widths from side to side, and by bowFrac of
	// the longer side.
	bowSW   = 0.5
	bowFrac = 0.0005
	// The paper is taken as bent only when its own edge is, as seen in the
	// photo, and strokes on it bend by the same surface: arches, gables,
	// cambers and long curves in a row are drawn bent just as paper bends,
	// also where a frame would be, but the paper's edge is cut straight. A
	// frame runs within frameZone of the way across and for frameShare of
	// the sheet's length.
	frameZone  = 0.1
	frameShare = 0.75
	// straightened: the correction must leave at most this share of the
	// bends of the paper's edges, and of the strokes'.
	straightened = 0.5
	// longShare: no stroke this share of the sheet long may come out
	// clearly more bent than it was, as the frame does around drawn arches.
	longShare = 0.4
	// Paper is one smooth surface, so its edges and what lies near them
	// tell how it bends further in: a stroke there that bends otherwise by
	// more than ownShare of the most those bend, or by ownFrac of the
	// longer side (0.8 mm on 11x17), is drawn bent. A drawn curve that
	// differs by less is still straightened.
	ownShare = 0.6
	ownFrac  = 0.0018
)

// bend is a correction for bent paper: flat position q of the corrected
// image shows what lies at q + (x, y) in the image flattened as a plane.
// The shifts are bilinear between nodes size pixels apart.
type bend struct {
	size       float64
	cols, rows int
	x, y       []float64
}

// shift returns the shift at q.
func (b *bend) shift(q Point) (dx, dy float64) {
	u, v := q.X/b.size, q.Y/b.size
	i := min(max(int(u), 0), b.cols-2)
	j := min(max(int(v), 0), b.rows-2)
	u = math.Min(math.Max(u-float64(i), 0), 1)
	v = math.Min(math.Max(v-float64(j), 0), 1)
	n := j*b.cols + i
	mix := func(g []float64) float64 {
		top := g[n] + u*(g[n+1]-g[n])
		bot := g[n+b.cols] + u*(g[n+b.cols+1]-g[n+b.cols])
		return top + v*(bot-top)
	}
	return mix(b.x), mix(b.y)
}

// scaled returns b for an image s times the size.
func (b *bend) scaled(s float64) *bend {
	t := &bend{size: b.size * s, cols: b.cols, rows: b.rows, x: slices.Clone(b.x), y: slices.Clone(b.y)}
	for n := range t.x {
		t.x[n] *= s
		t.y[n] *= s
	}
	return t
}

// turned returns b for an image turned by the rotation R, which maps its
// positions to b's.
func (b *bend) turned(R [9]float64) *bend {
	t := &bend{size: b.size, cols: b.cols, rows: b.rows, x: make([]float64, len(b.x)), y: make([]float64, len(b.y))}
	for n := range t.x {
		dx, dy := b.shift(applyH(R, Point{float64(n%b.cols) * b.size, float64(n/b.cols) * b.size}))
		t.x[n], t.y[n] = R[0]*dx+R[3]*dy, R[1]*dx+R[4]*dy
	}
	return t
}

// sound reports whether the shifts are what paper may make: none over
// surfaceMaxShift, and none changing so fast that the sheet would fold over.
func (b *bend) sound(long float64) bool {
	most, over := surfaceMaxShift*long, 0
	for n := range b.x {
		if !(b.x[n]*b.x[n]+b.y[n]*b.y[n] <= most*most) {
			return false
		}
		i, j := n%b.cols, n/b.cols
		d := 0.0
		for _, g := range [2][]float64{b.x, b.y} {
			if i > 0 {
				d = math.Max(d, math.Abs(g[n]-g[n-1]))
			}
			if j > 0 {
				d = math.Max(d, math.Abs(g[n]-g[n-b.cols]))
			}
		}
		if d > surfaceSqueeze*b.size {
			over++
		}
		if d > 2*surfaceSqueeze*b.size {
			return false
		}
	}
	return float64(over) <= surfaceSteep*float64(len(b.x))
}

// rowShifts sets sx, sy to the shifts at height y at each column of
// nodes.
func (b *bend) rowShifts(y float64, sx, sy []float64) {
	v := y / b.size
	j := min(max(int(v), 0), b.rows-2)
	v = math.Min(math.Max(v-float64(j), 0), 1)
	for i := range b.cols {
		n := j*b.cols + i
		sx[i] = b.x[n] + v*(b.x[n+b.cols]-b.x[n])
		sy[i] = b.y[n] + v*(b.y[n+b.cols]-b.y[n])
	}
}

// warp is the function warp with the correction taken before H. Where the
// paper bulges over the straight line between two corners, the photo shows
// that too, so nothing of it is lost.
func (b *bend) warp(src *image.Gray, w, h int, H [9]float64) *image.Gray {
	out := image.NewGray(image.Rect(0, 0, w, h))
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	parallelRows(h, func(y0, y1 int) {
		sx, sy := make([]float64, b.cols), make([]float64, b.cols)
		for y := y0; y < y1; y++ {
			qy := float64(y) + 0.5
			b.rowShifts(qy, sx, sy)
			for x := range w {
				qx := float64(x) + 0.5
				u := qx / b.size
				i := min(int(u), b.cols-2)
				u -= float64(i)
				p := applyH(H, Point{qx + sx[i] + u*(sx[i+1]-sx[i]), qy + sy[i] + u*(sy[i+1]-sy[i])})
				out.Pix[y*w+x] = bilinear(src, sw, sh, p.X-0.5, p.Y-0.5)
			}
		}
	})
	return out
}

// flatSheet is a sheet that was flattened as one plane, as findBend looks
// at it.
type flatSheet struct {
	gray, ink *image.Gray
	sw        float64     // the usual width of ink lines
	sides     [4]longLine // from followSides
	foot      Point       // the point under the camera
	mid       Point       // what the middle of the photo shows
}

// unbend finds the correction for the sheet with corners q in src that H
// flattens to gray and ink, with lines about sw wide, for a focal length of
// focal pixels. It returns nil when the paper is not shown to be bent or it
// cannot be told how; seen then tells whether it looks bent all the same.
func unbend(src *image.Gray, q [4]Point, H [9]float64, gray, ink *image.Gray, sw, focal float64) (b *bend, seen bool) {
	inv, ok := invertH(H)
	if !ok {
		return nil, false
	}
	pw, ph := float64(src.Rect.Dx()), float64(src.Rect.Dy())
	w, h := float64(gray.Rect.Dx()), float64(gray.Rect.Dy())
	f := &flatSheet{gray: gray, ink: ink, sw: sw, foot: footOf(H, w, h, pw, ph, focal), mid: Point{w / 2, h / 2}}
	if m, ok := inFront(inv, Point{pw / 2, ph / 2}); ok {
		f.mid = m
	}
	far := math.Max(w, h) // corners that outline no sheet can put a side anywhere
	f.sides = followSides(src, q, func(p Point) (Point, bool) {
		p, ok := inFront(inv, p)
		return p, ok && p.X > -far && p.Y > -far && p.X < 2*far && p.Y < 2*far
	})
	return findBend(f)
}

// findBend finds the correction for f, or nil: when the edges of the paper
// cannot be seen (a scan, a crop to the paper) or none is bent, when no
// stroke is, when the strokes do not become straight by what makes the edges
// so, or when the shifts are more than paper makes. seen reports whether the
// paper looks bent all the same; see seenBent.
func findBend(f *flatSheet) (b *bend, seen bool) {
	w, h := float64(f.gray.Rect.Dx()), float64(f.gray.Rect.Dy())
	long, sw := math.Max(w, h), f.sw
	if !(sw >= 1) || math.Min(w, h) < 64 || long > 8*math.Min(w, h) {
		return nil, false
	}
	thr := math.Max(math.Max(bowSW*sw, bowFrac*long), 1)
	edges := [2][2]longLine{{f.sides[0], f.sides[2]}, {f.sides[3], f.sides[1]}}
	across := [2]float64{h, w}
	var ls []*straightLine
	most := 0.0
	var steep [2]float64
	for i := range edges {
		for j, e := range edges[i] {
			if len(e.t) == 0 {
				continue
			}
			b, _ := bow(e)
			most, steep[i] = math.Max(most, b), math.Max(steep[i], e.steepest())
			ls = append(ls, &straightLine{longLine: e, vert: i == 1, side: true, at: float64(j) * across[i], bow: b})
		}
	}
	if most <= thr {
		return nil, false
	}

	var ax [2]*axis
	sides, foot := slices.Clone(ls), f.foot
	for i := range ax {
		ax[i] = newAxis(followStrokes(f.ink, f.gray, i == 1, sw), across[1-i], across[i], sw, edges[i])
		ax[i].held = append(ax[i].held, thickStrokes(f.ink, f.gray, i == 1, sw)...)
		for _, l := range longest(ax[i].ss, surfaceStrokes) {
			b, _ := bow(l)
			ls = append(ls, &straightLine{longLine: l, vert: i == 1, bow: b, frame: ax[i].framed(l), most: steep[i]})
		}
	}
	// A side of the paper that is bent where the stroke next to it is not
	// is worn, cut askew or lies under another sheet, and says nothing of
	// the paper: when no other side is bent, the paper is flat.
	bent := 0.0
	for _, e := range sides {
		i := 0
		if e.vert {
			i = 1
		}
		if !e.worn(ls[len(sides):], frameZone*across[i], thr, [2]float64{foot.Y, foot.X}[i]) {
			bent = math.Max(bent, e.bow)
		}
	}
	if bent <= thr {
		return nil, false
	}
	s := newSurface(w, h)
	s.foot, s.mid = foot, f.mid
	if !s.fit(ls, math.Max(thr, math.Min(ownShare*most, ownFrac*long))) || !s.straightens(ls, thr) {
		return nil, seenBent(ls, thr, foot)
	}
	for i, a := range ax {
		for _, l := range a.held {
			b, _ := bow(l)
			if s.worse(&straightLine{longLine: l, vert: i == 1, bow: b}, thr) {
				return nil, seenBent(ls, thr, foot)
			}
		}
	}
	b = s.bend()
	if !b.sound(long) {
		return nil, seenBent(ls, thr, foot)
	}
	return b, true
}

// Paper that was not corrected looks bent when two opposite sides are bent
// alike and as far as each lies from the foot, to within sidesAlike: worn or
// ill-cut sides are not, but for two worn just the same way that lie as far
// from the foot, to within sidesEven. There, or where the opposite side is
// not seen, strokes have to bend as the side does: seenStrokes at least, and
// seenShare times as many as do not. The side that is bent the most is so by
// seenBow times what counts as bent at least: less is told too badly.
const (
	seenBow     = 2
	sidesAlike  = 1.15
	sidesEven   = 1.2
	seenStrokes = 2
	seenShare   = 4
)

// seenBent reports whether the sides of the paper among ls, with the strokes
// along them, show that it is bent, though not how.
func seenBent(ls []*straightLine, thr float64, foot Point) bool {
	near := func(v, times float64) bool { return v >= 1/times && v <= times }
	as, not, most := 0, 0, 0.0
	for _, e := range ls {
		if e.side {
			most = math.Max(most, e.bow)
		}
	}
	if most < seenBow*thr {
		return false
	}
	for _, e := range ls {
		if !e.side {
			continue
		}
		f := foot.Y
		if e.vert {
			f = foot.X
		}
		against := false // the opposite side is, that the paper bends here
		for _, o := range ls {
			if !o.side || o.vert != e.vert || o == e {
				continue
			}
			far := (o.at - f) / (e.at - f)
			there, says := o.bendsAs(&e.longLine, thr)
			back, saysToo := e.bendsAs(&o.longLine, thr)
			alike := near(there/far, sidesAlike) && near(back*far, sidesAlike)
			if says && saysToo && alike && !near(math.Abs(far), sidesEven) {
				return true
			}
			against = says && !alike
		}
		for _, l := range ls {
			if agrees, says, _ := e.heldBy(l, thr, f); says && !agrees {
				not++
			} else if says && !against {
				as++
			}
		}
	}
	return as >= seenStrokes && as >= seenShare*not
}

// bendsAs is how much of the bend that the side e of the paper has along
// the stroke l is in l too: 1 when it bends just so, 0 when it is straight
// or bends otherwise, less when it bends the other way. says is false when
// e cannot be seen along l or is not bent there by more than thr.
func (l *longLine) bendsAs(e *longLine, thr float64) (share float64, says bool) {
	o := longLine{len: l.len}
	var own []float64
	for i, t := range l.t {
		if c, ok := e.at(t); ok {
			o.t, o.c, own = append(o.t, t), append(o.c, c), append(own, l.c[i])
		}
	}
	if len(o.t) < 8 || o.t[len(o.t)-1]-o.t[0] < 0.5*l.len {
		return 0, false
	}
	if b, _ := bow(o); b <= thr {
		return 0, false
	}
	w := make([]float64, len(o.t))
	for i := range w {
		w[i] = 1
	}
	a, b := throughPoints(o.t, o.c, w), throughPoints(o.t, own, w)
	var ee, el float64
	for i, t := range o.t {
		re := o.c[i] - a.a - a.b*(t-a.m)
		rl := own[i] - b.a - b.b*(t-b.m)
		ee += re * re
		el += re * rl
	}
	if !(ee > 0) {
		return 0, false
	}
	return el / ee, true
}

// bendShare is how much of a side's bend the stroke nearest it must have
// for the side to count as bent paper. Paper bends on smoothly, so a stroke
// within frameZone of the side has nearly all of it.
const bendShare = 0.5

// worn reports whether the nearest stroke within zone of the side e that
// runs along a bent stretch of it does not bend as e does there. What
// stands over the plane is moved by its distance from foot, the point under
// the camera, so a stroke that is not about as far across from there as the
// side says nothing.
func (e *straightLine) worn(ls []*straightLine, zone, thr, foot float64) bool {
	near, worn := zone, false
	for _, l := range ls {
		if d := math.Abs(l.mid() - e.at); d < near {
			if _, says, less := e.heldBy(l, thr, foot); says && (l.mid()-foot)*(e.at-foot) > 0 {
				near, worn = d, less
			}
		}
	}
	return worn
}

// heldBy reports whether the stroke l bends as the side e of the paper does
// along it, by half to twice as much, and whether by less than half; says is
// false when l cannot tell.
func (e *straightLine) heldBy(l *straightLine, thr, foot float64) (agrees, says, less bool) {
	if l.side || l.vert != e.vert {
		return false, false, false
	}
	far := (l.mid() - foot) / (e.at - foot)
	if !(math.Abs(far) >= 0.5 && math.Abs(far) <= 2) {
		return false, false, false
	}
	share, says := l.bendsAs(&e.longLine, thr)
	share /= far // beyond the foot it bends the other way
	return share >= bendShare && share <= 1/bendShare, says, share < bendShare
}

// alone reports whether the one bent stroke that s straightens has nothing
// but itself to show that the paper is bent: it does not bend as a side of
// the paper beside it does, or another stroke within soleZone of that side
// is straight. A curve drawn beside a worn side looks so.
func (s *surface) alone(ls []*straightLine, thr float64) bool {
	var one *straightLine
	for _, l := range ls {
		if !l.side && !l.drawn && l.bow > thr {
			one = l
		}
	}
	if one == nil {
		return true
	}
	across, foot := s.h, s.foot.Y
	if one.vert {
		across, foot = s.w, s.foot.X
	}
	for _, e := range ls {
		if !e.side || math.Abs(one.mid()-e.at) > frameZone*across {
			continue
		}
		if agrees, says, _ := e.heldBy(one, thr, foot); !says || !agrees {
			continue
		}
		for _, l := range ls {
			if l == one || math.Abs(l.mid()-e.at) > soleZone*across {
				continue
			}
			if agrees, says, _ := e.heldBy(l, thr, foot); says && !agrees {
				return true
			}
		}
		return false
	}
	return true
}

// soleZone is how far from a side of the paper, as a share of the sheet
// across, a straight stroke speaks against the one bent stroke beside that
// side.
const soleZone = 0.6

// worse reports whether s leaves the long line l clearly more bent than it
// is.
func (s *surface) worse(l *straightLine, thr float64) bool {
	along := s.w
	if l.vert {
		along = s.h
	}
	b, _ := bow(s.flat(l))
	return l.len >= longShare*along && b > l.bow+thr
}

// bentStrokes is how many strokes must be bent as the surface is. One alone
// may be a curve drawn near a side of the paper that is worn the same way,
// and counts only as alone tells.
const bentStrokes = 2

// straightens reports whether the sides of the paper, and the strokes that
// are not drawn bent, are far straighter by s than they were, with
// bentStrokes bent strokes at least among them, or one that a side of the
// paper bears out, and no long one worse, drawn bent or not.
func (s *surface) straightens(ls []*straightLine, thr float64) bool {
	var was, is [2]float64 // of the sides, of the strokes
	bends := 0
	for _, l := range ls {
		if s.worse(l, thr) {
			return false
		}
		if l.drawn {
			continue
		}
		o := 0
		if !l.side {
			o = 1
			if l.bow > thr {
				bends++
			}
		}
		b, _ := bow(s.flat(l))
		was[o] += l.len * (l.bow * l.bow)
		is[o] += l.len * (b * b)
	}
	const share = straightened * straightened
	if bends < bentStrokes && s.alone(ls, thr) {
		return false
	}
	return is[0] <= share*was[0] && is[1] <= share*was[1]
}
