package geom

import "math"

// Rect is an axis-aligned rectangle (a bounding box) from Min to Max.
// It is closed: points on its edges are inside it.
//
// A Rect with Min.X > Max.X or Min.Y > Max.Y is empty; [EmptyRect] is
// the canonical empty Rect and the identity for [Rect.Union] and
// [Rect.Extend]. A Rect with Min == Max is not empty: it is the bounds of
// a single point.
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
func RectXYWH(x, y, w, h float64) Rect { panic(errUnimplemented) }

// BoundsOf returns the smallest Rect containing all of pts, or EmptyRect
// when pts is empty. Non-finite points are skipped.
func BoundsOf(pts ...Point) Rect { panic(errUnimplemented) }

// XYWH returns Min.X, Min.Y and the width and height. image/gfx's Rect
// converts with gfx.Rect{X: x, Y: y, W: w, H: h}. An empty r returns all
// zeros.
func (r Rect) XYWH() (x, y, w, h float64) { panic(errUnimplemented) }

// IsEmpty reports whether r contains no point.
func (r Rect) IsEmpty() bool { panic(errUnimplemented) }

// Dx returns the width, or 0 when r is empty.
func (r Rect) Dx() float64 { panic(errUnimplemented) }

// Dy returns the height, or 0 when r is empty.
func (r Rect) Dy() float64 { panic(errUnimplemented) }

// Center returns the midpoint of r. It is meaningless for an empty r.
func (r Rect) Center() Point { panic(errUnimplemented) }

// Contains reports whether p lies in r, edges included.
func (r Rect) Contains(p Point) bool { panic(errUnimplemented) }

// ContainsRect reports whether s lies entirely in r. An empty s is
// contained in every Rect.
func (r Rect) ContainsRect(s Rect) bool { panic(errUnimplemented) }

// Overlaps reports whether r and s share at least one point (touching
// edges count).
func (r Rect) Overlaps(s Rect) bool { panic(errUnimplemented) }

// Intersect returns the common part of r and s, which may be empty.
func (r Rect) Intersect(s Rect) Rect { panic(errUnimplemented) }

// Union returns the smallest Rect containing r and s. An empty argument
// is ignored.
func (r Rect) Union(s Rect) Rect { panic(errUnimplemented) }

// Extend returns the smallest Rect containing r and p. A non-finite p is
// ignored.
func (r Rect) Extend(p Point) Rect { panic(errUnimplemented) }

// Inset returns r shrunk by d on every side (grown when d is negative).
// The result may be empty.
func (r Rect) Inset(d float64) Rect { panic(errUnimplemented) }

// Transform returns the bounding box of r's four corners after m. An
// empty r stays empty.
func (r Rect) Transform(m Affine) Rect { panic(errUnimplemented) }

// Ring returns r's corners as a counter-clockwise ring starting at Min,
// or nil when r is empty.
func (r Rect) Ring() Ring { panic(errUnimplemented) }
