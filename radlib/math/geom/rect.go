package geom

import "math"

// Rect is an axis-aligned rectangle (a bounding box) from Min to Max.
// It is closed: points on its edges are inside it.
//
// A Rect with Min.X > Max.X or Min.Y > Max.Y, or with a NaN coordinate,
// is empty; [EmptyRect] is the canonical empty Rect and the identity for
// [Rect.Union] and [Rect.Extend]. A Rect with Min == Max is not empty: it
// is the bounds of a single point.
//
// The zero value is the single point (0, 0), not an empty rectangle, so
// start a running bounding box from EmptyRect (or use [BoundsOf]), not
// from Rect{}.
//
// Unlike image/gfx's Rect (position and size, half-open) a geom Rect is
// stored by corners and is closed, which makes unions, empty boxes and
// exact containment tests simple. [RectXYWH] and [Rect.XYWH] convert.
type Rect struct{ Min, Max Point }

// EmptyRect is the empty rectangle, Min = (+Inf, +Inf) and
// Max = (−Inf, −Inf). Do not modify it.
var EmptyRect = Rect{Min: Point{math.Inf(1), math.Inf(1)}, Max: Point{math.Inf(-1), math.Inf(-1)}}

// RectXYWH returns the rectangle with corner (x, y), width w and height
// h. Negative sizes extend left or down from (x, y).
func RectXYWH(x, y, w, h float64) Rect {
	return Rect{Point{math.Min(x, x+w), math.Min(y, y+h)}, Point{math.Max(x, x+w), math.Max(y, y+h)}}
}

// BoundsOf returns the smallest Rect containing all of pts, or EmptyRect
// when pts is empty. Non-finite points are skipped.
func BoundsOf(pts ...Point) Rect {
	r := EmptyRect
	for _, p := range pts {
		r = r.Extend(p)
	}
	return r
}

// XYWH returns Min.X, Min.Y and the width and height. image/gfx's Rect
// converts with gfx.Rect{X: x, Y: y, W: w, H: h}. An empty r returns all
// zeros.
func (r Rect) XYWH() (x, y, w, h float64) {
	if r.IsEmpty() {
		return 0, 0, 0, 0
	}
	return r.Min.X, r.Min.Y, r.Max.X - r.Min.X, r.Max.Y - r.Min.Y
}

// IsEmpty reports whether r contains no point.
func (r Rect) IsEmpty() bool { return !(r.Min.X <= r.Max.X && r.Min.Y <= r.Max.Y) }

// IsFinite reports whether all four coordinates are finite. An empty
// Rect such as EmptyRect is not finite.
func (r Rect) IsFinite() bool { return r.Min.IsFinite() && r.Max.IsFinite() }

// Dx returns the width, or 0 when r is empty.
func (r Rect) Dx() float64 {
	if r.IsEmpty() {
		return 0
	}
	return r.Max.X - r.Min.X
}

// Dy returns the height, or 0 when r is empty.
func (r Rect) Dy() float64 {
	if r.IsEmpty() {
		return 0
	}
	return r.Max.Y - r.Min.Y
}

// Center returns the midpoint of r. It is meaningless for an empty r.
func (r Rect) Center() Point {
	return Point{r.Min.X/2 + r.Max.X/2, r.Min.Y/2 + r.Max.Y/2}
}

// Contains reports whether p lies in r, edges included.
func (r Rect) Contains(p Point) bool {
	return r.Min.X <= p.X && p.X <= r.Max.X && r.Min.Y <= p.Y && p.Y <= r.Max.Y
}

// ContainsRect reports whether s lies entirely in r. An empty s is
// contained in every Rect.
func (r Rect) ContainsRect(s Rect) bool {
	if s.IsEmpty() {
		return true
	}
	return r.Min.X <= s.Min.X && s.Max.X <= r.Max.X && r.Min.Y <= s.Min.Y && s.Max.Y <= r.Max.Y
}

// Overlaps reports whether r and s share at least one point (touching
// edges count).
func (r Rect) Overlaps(s Rect) bool {
	return !r.IsEmpty() && !s.IsEmpty() &&
		r.Min.X <= s.Max.X && s.Min.X <= r.Max.X && r.Min.Y <= s.Max.Y && s.Min.Y <= r.Max.Y
}

// Intersect returns the common part of r and s, or EmptyRect.
func (r Rect) Intersect(s Rect) Rect {
	o := Rect{
		Point{math.Max(r.Min.X, s.Min.X), math.Max(r.Min.Y, s.Min.Y)},
		Point{math.Min(r.Max.X, s.Max.X), math.Min(r.Max.Y, s.Max.Y)},
	}
	if o.IsEmpty() {
		return EmptyRect
	}
	return o
}

// Union returns the smallest Rect containing r and s. An empty argument
// is ignored.
func (r Rect) Union(s Rect) Rect {
	if s.IsEmpty() {
		return r
	}
	if r.IsEmpty() {
		return s
	}
	return Rect{
		Point{math.Min(r.Min.X, s.Min.X), math.Min(r.Min.Y, s.Min.Y)},
		Point{math.Max(r.Max.X, s.Max.X), math.Max(r.Max.Y, s.Max.Y)},
	}
}

// Extend returns the smallest Rect containing r and p. A non-finite p is
// ignored.
func (r Rect) Extend(p Point) Rect {
	if !p.IsFinite() {
		return r
	}
	return r.Union(Rect{p, p})
}

// Inset returns r shrunk by d on every side (grown when d is negative).
// The result may be empty; an empty r stays empty.
func (r Rect) Inset(d float64) Rect {
	if r.IsEmpty() {
		return EmptyRect
	}
	o := Rect{Point{r.Min.X + d, r.Min.Y + d}, Point{r.Max.X - d, r.Max.Y - d}}
	if o.IsEmpty() {
		return EmptyRect
	}
	return o
}

// Transform returns the bounding box of r's four corners after m. An
// empty r stays empty.
func (r Rect) Transform(m Affine) Rect {
	if r.IsEmpty() {
		return EmptyRect
	}
	return BoundsOf(m.Apply(r.Min), m.Apply(Point{r.Max.X, r.Min.Y}), m.Apply(r.Max), m.Apply(Point{r.Min.X, r.Max.Y}))
}

// Ring returns r's corners as a counter-clockwise ring starting at Min,
// or nil when r is empty.
func (r Rect) Ring() Ring {
	if r.IsEmpty() {
		return nil
	}
	return Ring{r.Min, {r.Max.X, r.Min.Y}, r.Max, {r.Min.X, r.Max.Y}}
}

// dist returns the distance from p to the nearest point of r (0 when p is
// inside), or +Inf when r is empty.
func (r Rect) dist(p Point) float64 {
	if r.IsEmpty() {
		return math.Inf(1)
	}
	dx := math.Max(0, math.Max(r.Min.X-p.X, p.X-r.Max.X))
	dy := math.Max(0, math.Max(r.Min.Y-p.Y, p.Y-r.Max.Y))
	return math.Hypot(dx, dy)
}
