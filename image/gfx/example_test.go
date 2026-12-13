package gfx_test

import (
	"fmt"
	"image/color"

	"git.radon.win/radon/radlib-go/v2/image/gfx"
)

// Draw a filled circle with a gradient and a dashed outline, then read a
// pixel back. A *Surface is also an image.Image, so it can be encoded
// with image/png directly.
func Example() {
	s := gfx.NewSurface(100, 100)
	s.FillRect(gfx.Rect{W: 100, H: 100}, gfx.RGB(255, 255, 255))

	circle := gfx.NewPath().Circle(50, 50, 40)
	s.Fill(circle, gfx.LinearGradient{
		Start: gfx.Pt(10, 0), End: gfx.Pt(90, 0),
		Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGB(255, 0, 0)}, {Offset: 1, Color: gfx.RGB(0, 0, 255)}},
	})
	s.Stroke(circle, gfx.StrokeStyle{Width: 2, Dash: []float64{6, 4}}, gfx.RGB(0, 0, 0))

	r, g, b, _ := s.At(50, 50).RGBA()
	fmt.Println(r>>8, g>>8, b>>8)
	r, g, b, _ = s.At(2, 2).RGBA()
	fmt.Println(r>>8, g>>8, b>>8)
	// Output:
	// 126 0 129
	// 255 255 255
}

// Colours read and write as CSS hex text, so they can sit in JSON, TOML
// or YAML theme files.
func ExampleParseColor() {
	c, err := gfx.ParseColor("#0f88")
	if err != nil {
		panic(err)
	}
	fmt.Println(c.R, c.G, c.B, c.A)
	fmt.Println(c, c.WithAlpha(255))
	// Output:
	// 0 255 136 136
	// #00ff8888 #00ff88
}

// Shrink a 136 px bitmap (the size of a colour emoji strike) to a 17 px
// cell. Bilinear filtering would read only a few of the source pixels
// under each cell pixel; ResampleArea averages all of them, so a
// one-pixel checkerboard turns into its mean grey instead of moiré.
func ExampleResize() {
	strike := gfx.NewSurface(136, 136)
	strike.Clear(gfx.RGB(0, 0, 0))
	for y := 0; y < 136; y++ {
		for x := y % 2; x < 136; x += 2 {
			strike.Set(x, y, color.White)
		}
	}
	cell := gfx.Resize(strike, 17, 17, gfx.ResampleArea)
	r, g, b, a := cell.At(8, 8).RGBA()
	fmt.Println(r>>8, g>>8, b>>8, a>>8)
	// Output:
	// 128 128 128 255
}
