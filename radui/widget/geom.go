package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Size is a width and height in logical pixels.
type Size struct{ W, H float64 }

// Insets are distances from the four edges of a rectangle. Where a
// right-to-left Flex, Grid, Stack, Padding or Base's default Arrange
// applies them (a padding or Base.Margin), Left is the start side and
// is kept on the right, and Right on the left; see Base.SetDirection.
type Insets struct{ Top, Right, Bottom, Left float64 }

// Pad returns equal insets on every side.
func Pad(v float64) Insets { return Insets{v, v, v, v} }

// PadXY returns insets of x on the left and right and y on the top and
// bottom.
func PadXY(x, y float64) Insets { return Insets{y, x, y, x} }

// H returns the total horizontal inset, Left plus Right.
func (in Insets) H() float64 { return in.Left + in.Right }

// V returns the total vertical inset, Top plus Bottom.
func (in Insets) V() float64 { return in.Top + in.Bottom }

// Shrink returns r with the insets removed.
func (in Insets) Shrink(r gfx.Rect) gfx.Rect {
	return gfx.Rect{X: r.X + in.Left, Y: r.Y + in.Top, W: max(0, r.W-in.H()), H: max(0, r.H-in.V())}
}

// Inf is an unbounded constraint (positive infinity). Treat it as a
// constant.
var Inf = math.Inf(1)

// Constraints bound the size a widget may take. Max values may be Inf.
type Constraints struct {
	// MinW and MinH are the smallest width and height allowed, MaxW
	// and MaxH the largest, in logical pixels.
	MinW, MinH, MaxW, MaxH float64
}

// Tight returns constraints that allow exactly s.
func Tight(s Size) Constraints { return Constraints{s.W, s.H, s.W, s.H} }

// Loose returns constraints from zero up to s.
func Loose(s Size) Constraints { return Constraints{0, 0, s.W, s.H} }

// Clamp returns s with each side limited to c's range. Where a minimum
// exceeds its maximum, the minimum wins.
func (c Constraints) Clamp(s Size) Size {
	return Size{clamp(s.W, c.MinW, c.MaxW), clamp(s.H, c.MinH, c.MaxH)}
}

// Deflate returns c with the insets taken off.
func (c Constraints) Deflate(in Insets) Constraints {
	return Constraints{
		MinW: max(0, c.MinW-in.H()), MinH: max(0, c.MinH-in.V()),
		MaxW: max(0, c.MaxW-in.H()), MaxH: max(0, c.MaxH-in.V()),
	}
}

// Loosen returns c with both minimums set to 0 and the maximums kept.
func (c Constraints) Loosen() Constraints { c.MinW, c.MinH = 0, 0; return c }

func clamp(v, lo, hi float64) float64 {
	if v > hi {
		v = hi
	}
	if v < lo {
		v = lo
	}
	return v
}

func contains(r gfx.Rect, p gfx.Point) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.W && p.Y < r.Y+r.H
}

func union(a, b gfx.Rect) gfx.Rect {
	if a.Empty() {
		return b
	}
	if b.Empty() {
		return a
	}
	x0, y0 := min(a.X, b.X), min(a.Y, b.Y)
	x1, y1 := max(a.X+a.W, b.X+b.W), max(a.Y+a.H, b.Y+b.H)
	return gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func finite(v, fallback float64) float64 {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		return fallback
	}
	return v
}
