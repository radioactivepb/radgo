package gfx_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/image/gfx"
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
