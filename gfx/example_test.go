package gfx_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// radui's gfx is radlib-go's image/gfx under the same names; see that
// package for the full set of Examples.
func Example() {
	s := gfx.NewSurface(100, 60)
	s.Clear(gfx.RGB(255, 255, 255))
	s.Fill(gfx.NewPath().RoundRect(gfx.Rect{X: 10, Y: 10, W: 80, H: 40}, 8), gfx.RGB(0, 150, 136))
	fmt.Println(s.At(50, 30), s.At(2, 2))
	// Output: {0 150 136 255} {255 255 255 255}
}
