package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
)

// near reports whether a and b are equal up to float rounding: for
// tests where two computations of one length add the same terms in a
// different order or are fused differently (arm64 fuses multiply-adds,
// #82), so the last bits differ and exactness is not the point (#87).
func near(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*max(1, math.Abs(a), math.Abs(b))
}

// nearRect is near for each field.
func nearRect(a, b gfx.Rect) bool {
	return near(a.X, b.X) && near(a.Y, b.Y) && near(a.W, b.W) && near(a.H, b.H)
}
