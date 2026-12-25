package text

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Glyph positions that are mathematically a tie for the pixel snap (a
// baseline at y.5, x on a quarter-pixel step) must not fall either way
// with the last bit of float error, and moving text by whole pixels
// must move its pixels by exactly as much, on both sides of zero.
// Scrolling copies pixels and relies on this: before the fix a list row
// painted at a scroll offset 10 pixels away landed one pixel lower
// than its copy (#87, TestScrollBlit with Noto Sans).
func TestDrawSnapTies(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(16, dv)
	draw := func(x, y float64) *gfx.Surface {
		s := gfx.NewSurface(80, 60)
		NewRenderer().DrawString(s, face, "Hgjy", x, y, gfx.RGB(0, 0, 0))
		return s
	}
	same := func(what string, a, b *gfx.Surface, dx, dy int) {
		t.Helper()
		n := 0
		for y := 0; y < a.H; y++ {
			for x := 0; x < a.W; x++ {
				bx, by := x+dx, y+dy
				var pb [4]uint8
				if bx >= 0 && by >= 0 && bx < b.W && by < b.H {
					copy(pb[:], b.Pix[by*b.Stride+bx*4:])
				}
				if [4]uint8(a.Pix[y*a.Stride+x*4:]) != pb {
					n++
				}
			}
		}
		if n > 0 {
			t.Errorf("%s: %d pixels differ", what, n)
		}
	}
	below := func(v float64) float64 { return math.Nextafter(v, math.Inf(-1)) }
	same("y tie", draw(10, 30.5), draw(10, below(30.5)), 0, 0)
	same("x tie", draw(10.125, 30), draw(below(10.125), 30), 0, 0)
	// 0.1+0.2 is 0.30000000000000004: a tie built by adding.
	same("y tie by sum", draw(10, 30.2+0.3), draw(10, 30+0.1+0.2+0.2), 0, 0)
	// Halfway between two steps of the first rounding, as at 150 % (#580).
	same("y tie of the steps", draw(10, 30.498046875), draw(10, below(30.498046875)), 0, 0)
	same("x tie of the steps", draw(10.123046875, 30), draw(below(10.123046875), 30), 0, 0)
	same("whole-pixel move", draw(10.375, 20.5), draw(13.375, 30.5), 3, 10)
	// A baseline above the surface; the descenders still show.
	same("move across zero", draw(10, -0.5), draw(10, 9.5), 0, 10)
}
