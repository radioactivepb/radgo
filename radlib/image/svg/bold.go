package svg

import (
	"math"
	"slices"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Synthetic bold: when bold text is asked for and the face has none, its
// glyphs are drawn with thicker outlines, as Chrome (Skia) draws them.
// The advances stay those of the face, also as in Chrome.

// boldThreshold is the weight from which text is bold, both asked for
// and in a face.
const boldThreshold = 600

// boldStrength is how far each side of a contour moves out, in font
// units. Skia makes a stem thicker by size/24 up to 9 px and size/32
// from 36 px, and by a ratio in between, half on each side. In font
// units the size drops out of all but the ratio.
func boldStrength(size, upem float64) float64 {
	t := min(max((size-9)/(36-9), 0), 1)
	k := 1.0/24 + t*(1.0/32-1.0/24)
	return upem * k / 2
}

// isBold reports whether a face can draw bold text by itself: its
// outlines are bold, or it has a wght axis that goes there. As in Chrome,
// a variable font is not emboldened even where font-variation-settings
// holds it at a lighter weight.
func (c *conv) isBold(f *sfnt.Font) bool {
	tc := c.textCache()
	b, ok := tc.bold[f]
	if ok {
		return b
	}
	b = heavy(f)
	for _, a := range c.axes(f) {
		if a.Tag == "wght" {
			b = a.Max >= boldThreshold
		}
	}
	tc.bold[f] = b
	return b
}

// heavy reports whether the outlines f draws are bold.
func heavy(f *sfnt.Font) bool {
	if f.Style().Weight >= boldThreshold {
		return true
	}
	// At a variable font's instance the flags still describe the default
	// one.
	if len(f.NormalizedCoords()) > 0 {
		return false
	}
	head, os2 := f.Table("head"), f.Table("OS/2")
	return len(head) >= 46 && head[45]&1 != 0 || len(os2) >= 64 && os2[63]&(1<<5) != 0
}

// vec is a point or a direction in font units.
type vec struct{ x, y float64 }

// emboldener thickens glyph outlines. It keeps its buffers from glyph to
// glyph.
type emboldener struct {
	parts []part
	segs  []sfnt.Segment
	pts   []vec // the points of one contour
	off   []bool
	dirs  []vec // unit direction and length of the edge after each point
	lens  []float64
	out   []vec // how far each point moves
	prev  []int // the edge that arrives at each point
}

// embolden returns segs with each contour's points moved h font units
// out of the filled area, as FreeType's FT_Outline_EmboldenXY does: the
// number of segments stays the same. The result is good until the next
// call.
//
// Outer contours grow and holes, which run the other way, shrink.
// Contours that run the same way and overlap still cover their union.
func (b *emboldener) embolden(segs []sfnt.Segment, h float64) []sfnt.Segment {
	b.segs = append(b.segs[:0], segs...)
	b.parts = b.parts[:0]
	// Outer contours run clockwise in TrueType and counterclockwise in
	// CFF. They enclose more than the holes, so the sign of the whole
	// area tells which this is.
	area := 0.0
	for i := 0; i < len(b.segs); {
		j := i + 1
		for j < len(b.segs) && b.segs[j].Op != sfnt.MoveTo {
			j++
		}
		p := partOf(b.segs[i:j])
		p.lo, p.hi = i, j
		b.parts = append(b.parts, p)
		area += p.area
		i = j
	}
	side := 1.0
	if area < 0 {
		side = -1
	}
	for i := range b.parts {
		p := &b.parts[i]
		s := side
		if p.area*side < 0 && !b.inside(p, side) {
			s = -side // it runs the wrong way, but is not a hole
		}
		b.contour(b.segs[p.lo:p.hi], h, s)
	}
	return b.segs
}

// maxNested bounds the contours that inside compares.
const maxNested = 64

// inside reports whether a contour can be a hole: whether its box lies in
// that of an outer contour.
func (b *emboldener) inside(p *part, side float64) bool {
	if len(b.parts) > maxNested {
		return true
	}
	for i := range b.parts {
		q := &b.parts[i]
		if q.area*side > 0 && q.min.x <= p.min.x && q.min.y <= p.min.y && q.max.x >= p.max.x && q.max.y >= p.max.y {
			return true
		}
	}
	return false
}

// part is one contour of a glyph.
type part struct {
	lo, hi   int     // its segments
	area     float64 // twice the area inside its points, signed
	min, max vec
}

func partOf(segs []sfnt.Segment) part {
	start := toVec(segs[0].Args[argCount(segs[0].Op)-1])
	p, last := part{min: start, max: start}, start
	for _, s := range segs {
		for _, a := range s.Args[:argCount(s.Op)] {
			q := toVec(a)
			p.area += last.x*q.y - q.x*last.y
			p.min = vec{min(p.min.x, q.x), min(p.min.y, q.y)}
			p.max = vec{max(p.max.x, q.x), max(p.max.y, q.y)}
			last = q
		}
	}
	p.area += last.x*start.y - start.x*last.y
	return p
}

func toVec(p sfnt.Point) vec { return vec{float64(p.X), float64(p.Y)} }

func argCount(op sfnt.Op) int {
	switch op {
	case sfnt.QuadTo:
		return 2
	case sfnt.CubicTo:
		return 3
	}
	return 1
}

// contour moves the points of one contour in place.
func (b *emboldener) contour(segs []sfnt.Segment, h, side float64) {
	b.pts, b.off = b.pts[:0], b.off[:0]
	for _, s := range segs {
		n := argCount(s.Op)
		for k, p := range s.Args[:n] {
			b.pts = append(b.pts, toVec(p))
			b.off = append(b.off, k < n-1)
		}
	}
	n := len(b.pts)
	// A contour that ends where it starts has that point once.
	closed := n > 1 && b.pts[n-1] == b.pts[0]
	if closed {
		n--
	}
	pts := b.pts[:n]
	b.dirs = slices.Grow(b.dirs[:0], n)[:n]
	b.lens = slices.Grow(b.lens[:0], n)[:n]
	b.out = slices.Grow(b.out[:0], n)[:n]
	anyEdge := -1
	for i := range pts {
		q := pts[(i+1)%n]
		dx, dy := q.x-pts[i].x, q.y-pts[i].y
		l := math.Hypot(dx, dy)
		b.lens[i], b.dirs[i] = l, vec{}
		if l > 0 {
			b.dirs[i], anyEdge = vec{dx / l, dy / l}, i
		}
	}
	if anyEdge < 0 {
		return // a single point has no sides
	}
	// Points at the same place share the edges around them: the last
	// edge with a length before them and the first after.
	b.prev = slices.Grow(b.prev[:0], n)[:n]
	e := anyEdge
	for i := range pts {
		b.prev[i] = e
		if b.lens[i] > 0 {
			e = i
		}
	}
	e = 0
	for b.lens[e] == 0 {
		e++
	}
	for i := n - 1; i >= 0; i-- {
		if b.lens[i] > 0 {
			e = i
		}
		p := b.prev[i]
		b.out[i] = shift(b.dirs[p], b.dirs[e], min(b.lens[p], b.lens[e]), h, side)
	}
	for i := range pts {
		pts[i].x += b.out[i].x
		pts[i].y += b.out[i].y
	}
	// A point TrueType implies, halfway between two control points,
	// stays halfway, so that the curve stays smooth.
	for i := range pts {
		p, q := (i+n-1)%n, (i+1)%n
		if b.off[i] || !b.off[p] || !b.off[q] {
			continue
		}
		o := func(k int) vec { return vec{pts[k].x - b.out[k].x, pts[k].y - b.out[k].y} }
		a, m, c := o(p), o(i), o(q)
		if math.Abs((a.x+c.x)/2-m.x) <= 0.5 && math.Abs((a.y+c.y)/2-m.y) <= 0.5 {
			pts[i] = vec{(pts[p].x + pts[q].x) / 2, (pts[p].y + pts[q].y) / 2}
		}
	}
	if closed {
		b.pts[n] = pts[0]
	}
	k := 0
	for i := range segs {
		for a := range argCount(segs[i].Op) {
			segs[i].Args[a] = sfnt.Point{X: float32(b.pts[k].x), Y: float32(b.pts[k].y)}
			k++
		}
	}
}

// shift is how far a point moves between an edge running along u and one
// running along v, the shorter of them l long: to where the two edges,
// each moved h sideways, meet.
func shift(u, v vec, l, h, side float64) vec {
	// The normals away from the filled area.
	a := vec{side * u.y, -side * u.x}
	b := vec{side * v.y, -side * v.x}
	sum := vec{a.x + b.x, a.y + b.y}
	d := 1 + u.x*v.x + u.y*v.y // 1 + cos of the turn
	if d < 1.0/8 {
		// The corner would reach out more than 4 times h, past Skia's
		// miter limit, where it is bevelled: move to the bevel's middle.
		return vec{sum.x * h / 2, sum.y * h / 2}
	}
	// At a concave corner the edges get shorter. As FreeType does, stop
	// before a short one turns around.
	if q := -side * (u.x*v.y - u.y*v.x); q > 0 && h*q > l*d {
		return vec{sum.x * l / q, sum.y * l / q}
	}
	return vec{sum.x * h / d, sum.y * h / d}
}
