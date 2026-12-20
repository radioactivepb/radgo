package layout

import (
	"image"
	"math"
	"math/bits"
)

// Unit is a length in CSS pixels stored as a fixed-point integer: 64
// Units are one CSS px, so one Unit is 1/64 px (Blink's LayoutUnit has the
// same resolution, which lets geometry be compared with Chrome exactly).
// See "CSS pixels, Units and device pixels" in the package doc.
//
// All layout arithmetic is done in Units, so results are exact,
// associative and identical on every platform. Arithmetic through the
// methods saturates at [MinUnit] and [MaxUnit] instead of wrapping;
// plain Go operators (+, -) do not saturate and should only be used on
// values known to be small.
//
// The zero Unit is 0 px.
type Unit int32

// UnitsPerPx is the number of Units in one CSS pixel.
const UnitsPerPx = 64

// MaxUnit and MinUnit bound Unit: about ±33.5 million CSS px. The range
// is symmetric, so negating a valid Unit never overflows. Results that
// would fall outside saturate to these values.
const (
	MaxUnit Unit = math.MaxInt32
	MinUnit Unit = -math.MaxInt32
)

// Px converts CSS pixels to Units, rounding to the nearest 1/64 px with
// halves away from zero (math.Round). NaN gives 0; ±Inf and values
// outside the range saturate.
func Px(px float64) Unit {
	switch {
	case px != px:
		return 0
	case px >= float64(MaxUnit)/UnitsPerPx:
		return MaxUnit
	case px <= float64(MinUnit)/UnitsPerPx:
		return MinUnit
	}
	return Unit(math.Round(px * UnitsPerPx))
}

// Float returns u in CSS pixels. It is exact: every Unit is a float64.
func (u Unit) Float() float64 { return float64(u) / UnitsPerPx }

// Add returns u+v, saturating.
func (u Unit) Add(v Unit) Unit { return sat(int64(u) + int64(v)) }

// Sub returns u-v, saturating.
func (u Unit) Sub(v Unit) Unit { return sat(int64(u) - int64(v)) }

// MulDiv returns u×n/d rounded to the nearest Unit, halves away from
// zero, saturating. The product is computed in 128 bits, so any int64 n
// and d work. d == 0 gives 0. It is how layout applies percentages
// (n/d = p/100) and font-unit scaling (size/unitsPerEm) without floats.
func (u Unit) MulDiv(n, d int64) Unit {
	if d == 0 || u == 0 || n == 0 {
		return 0
	}
	neg := (u < 0) != (n < 0) != (d < 0)
	a, b, c := abs64(int64(u)), abs64(n), abs64(d)
	hi, lo := bits.Mul64(a, b)
	if hi >= c {
		return sign(neg, MaxUnit)
	}
	q, r := bits.Div64(hi, lo, c)
	if q > uint64(MaxUnit) {
		return sign(neg, MaxUnit)
	}
	if r >= c-r {
		q++ // q <= MaxUnit here, so this cannot wrap
	}
	if q > uint64(MaxUnit) {
		return sign(neg, MaxUnit)
	}
	return sign(neg, Unit(q))
}

// Scale returns u×f rounded to the nearest Unit, saturating; NaN gives 0.
// Layout uses it only where CSS gives a real number, such as a unitless
// line-height.
func (u Unit) Scale(f float64) Unit { return Px(u.Float() * f) }

// Floor returns the largest whole CSS px not above u, as Units.
func (u Unit) Floor() Unit { return sat(int64(u) &^ (UnitsPerPx - 1)) }

// Ceil returns the smallest whole CSS px not below u, as Units.
func (u Unit) Ceil() Unit { return sat(-(-int64(u) &^ (UnitsPerPx - 1))) }

// Round returns u rounded to a whole CSS px, halves up (toward +∞), as
// Units. Halves up, unlike [Px], so that rounding both edges of adjacent
// boxes never opens a gap.
func (u Unit) Round() Unit { return sat((int64(u) + UnitsPerPx/2) &^ (UnitsPerPx - 1)) }

func sat(v int64) Unit {
	switch {
	case v > int64(MaxUnit):
		return MaxUnit
	case v < int64(MinUnit):
		return MinUnit
	}
	return Unit(v)
}

func abs64(v int64) uint64 {
	if v < 0 {
		return uint64(-(v + 1)) + 1
	}
	return uint64(v)
}

func sign(neg bool, u Unit) Unit {
	if neg {
		return -u
	}
	return u
}

// Point is a physical position in CSS px (Units): X grows right, Y grows
// down. What it is relative to depends on where it comes from; each
// method that returns one says. The zero Point is the origin.
type Point struct{ X, Y Unit }

// Add returns p+q, saturating per component.
func (p Point) Add(q Point) Point { return Point{p.X.Add(q.X), p.Y.Add(q.Y)} }

// Size is a physical width and height in CSS px (Units). Sizes in
// fragments are never negative. The zero Size is empty.
type Size struct{ W, H Unit }

// Rect is a physical rectangle in CSS px (Units): top-left corner and
// size. It is empty when W or H is zero or negative. The zero Rect is an
// empty rect at the origin.
type Rect struct {
	Point
	Size
}

// Empty reports whether r has no area.
func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Contains reports whether p is inside r, edges half-open:
// [X, X+W) × [Y, Y+H). Empty rects contain nothing.
func (r Rect) Contains(p Point) bool {
	return !r.Empty() && p.X >= r.X && p.Y >= r.Y && p.X < r.X.Add(r.W) && p.Y < r.Y.Add(r.H)
}

// Union returns the smallest rect containing r and s. An empty rect does
// not contribute: the union of an empty rect and s is s.
func (r Rect) Union(s Rect) Rect { panic("unimplemented") }

// Intersect returns the overlap of r and s, or the zero Rect when they do
// not overlap.
func (r Rect) Intersect(s Rect) Rect { panic("unimplemented") }

// Edges are per-side lengths in CSS px (Units), such as margins, border
// widths or padding, in CSS order. Margins may be negative; borders and
// padding never are. The zero Edges are all 0.
type Edges struct{ Top, Right, Bottom, Left Unit }

// Horizontal returns Left+Right, saturating.
func (e Edges) Horizontal() Unit { return e.Left.Add(e.Right) }

// Vertical returns Top+Bottom, saturating.
func (e Edges) Vertical() Unit { return e.Top.Add(e.Bottom) }

// Snapping holds the rules that turn CSS-px geometry into device pixels
// for painting, so that the CPU oracle and the GPU renderer snap the same
// way (see "CSS pixels, Units and device pixels" in the package doc).
// Layout never snaps except border widths ([Snapping.BorderWidth], used
// by the [Computer]); the paint emitter applies the rest.
//
// Input rects and points are CSS px in Units; outputs are device pixels
// where the method says so. Device coordinates are CSS coordinates times
// Scale, with CSS (0, 0) at device (0, 0).
//
// A Snapping is a plain value and safe for concurrent use. The zero
// value has Scale 0, which every method treats as 1.
type Snapping struct {
	// Scale is device pixels per CSS px (the device pixel ratio). Zero,
	// negative or NaN means 1.
	Scale float64
}

// Rect snaps a box edge rect (background, border, image destination,
// clip) to device pixels: each of the four edges is rounded to the
// nearest device pixel independently, halves up, so boxes that touch in
// CSS px touch on screen, with no gap or overlap at fractional scales. A
// rect that is not empty in CSS px but would round to zero width or
// height keeps one device pixel in that axis.
func (s Snapping) Rect(r Rect) image.Rectangle { panic("unimplemented") }

// BorderWidth snaps a border, outline or column-rule width as CSS Values
// 4 requires: a width w > 0 becomes floor(w×Scale) device pixels, but at
// least 1; 0 stays 0. The result is returned in CSS px (as Units), ready
// to be a computed value. For example, 1px at Scale 1.5 stays 1 device
// pixel, so the result is 2/3 px (43 Units, rounded).
func (s Snapping) BorderWidth(w Unit) Unit { panic("unimplemented") }

// ScrollOffset rounds a scroll offset (CSS px) to whole device pixels
// and returns it in CSS px (Units), so that a scrolled layer can be
// blitted and text keeps its subpixel phase.
func (s Snapping) ScrollOffset(p Point) Point { panic("unimplemented") }

// Baseline returns the device-pixel y of a text baseline given in CSS
// px: y×Scale rounded to a whole device pixel. Glyph x positions are not
// snapped here: the display list rounds the pen x to a quarter device
// pixel when it rasterizes, the rule radui's text package uses.
func (s Snapping) Baseline(y Unit) int { panic("unimplemented") }

// Caret returns the device rect of a caret at x (CSS px) from top to
// bottom (CSS px) with the given width (CSS px): x is rounded to a whole
// device pixel, the width becomes max(1, round(width×Scale)) device
// pixels, top and bottom are snapped like [Snapping.Rect] edges.
func (s Snapping) Caret(x, top, bottom, width Unit) image.Rectangle { panic("unimplemented") }
