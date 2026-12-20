package gfx_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Fill a shape with a gradient and sample it: the left edge is dark and
// the right edge light.
func ExampleLinearGradient() {
	s := gfx.NewSurface(100, 20)
	s.Clear(gfx.RGB(255, 255, 255))
	grad := gfx.LinearGradient{
		Start: gfx.Point{X: 0, Y: 0},
		End:   gfx.Point{X: 100, Y: 0},
		Stops: []gfx.Stop{
			{Offset: 0, Color: gfx.RGB(0, 0, 0)},
			{Offset: 1, Color: gfx.RGB(255, 255, 255)},
		},
	}
	s.Fill(gfx.NewPath().Rect(gfx.Rect{W: 100, H: 20}), grad)
	red := func(x int) uint32 {
		r, _, _, _ := s.At(x, 10).RGBA()
		return r >> 8
	}
	fmt.Println(red(2) < red(97))
	// Output: true
}
