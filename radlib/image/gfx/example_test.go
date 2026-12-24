package gfx_test

import (
	"fmt"
	"image"
	"image/color"

	"git.radon.win/radon/radgo/radlib/image/gfx"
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

// Rasterize glyph-like shapes with one Rasterizer and one Mask, so a run
// of cache misses allocates nothing once the buffers have grown, then
// fill a cell from a background rectangle far larger than RasterizeMask
// accepts by clipping it to the cell.
func ExampleRasterizer() {
	var z gfx.Rasterizer
	var buf gfx.Mask
	for _, r := range []float64{3, 6, 4} {
		m := z.Rasterize(&buf, gfx.NewPath().Circle(0, 0, r), gfx.Identity, 0)
		fmt.Println(m.W, m.H, m.X, m.Y, m.Pix[int(r)*m.Stride+int(r)])
	}

	bg := gfx.NewPath().Rect(gfx.Rect{X: -1e6, Y: -1e6, W: 2e6, H: 2e6})
	fmt.Println(gfx.RasterizeMask(bg, gfx.Identity, 0) == nil)
	cell := z.RasterizeClip(&buf, bg, gfx.Rotate(0.3), 0, image.Rect(40, 20, 60, 44))
	fmt.Println(cell.W, cell.H, cell.X, cell.Y, cell.Pix[0])
	// Output:
	// 6 6 -3 -3 255
	// 12 12 -6 -6 255
	// 8 8 -4 -4 255
	// true
	// 20 24 40 20 255
}

// Runs gives the edges of a shape as coverage and its inside as plain
// stretches of pixels.
func ExampleRasterizer_Runs() {
	var z gfx.Rasterizer
	p := gfx.NewPath().Rect(gfx.Rect{X: 1.5, Y: 0, W: 100, H: 2})
	window := image.Rect(0, 0, 1000, 1000)
	z.Runs(p, gfx.Identity, 0, window, window, func(y, x0, x1 int, cov []uint8) {
		fmt.Println(y, x0, x1, cov)
	})
	// Output:
	// 0 1 2 [128]
	// 0 2 101 []
	// 0 101 102 [128]
	// 1 1 2 [128]
	// 1 2 101 []
	// 1 101 102 [128]
}

// Src clears the rest of the clip, so a clip and Clear replace the pixels of
// a rectangle.
func ExampleBlendMode() {
	c := gfx.NewSurface(3, 1)
	c.Clear(gfx.RGB(255, 0, 0))
	c.Save()
	c.ClipRect(gfx.Rect{W: 1, H: 1})
	c.Clear(gfx.RGBA(0, 0, 255, 128))
	c.Restore()
	fmt.Println(c.Pixel(0, 0), c.Pixel(1, 0), c.Pixel(2, 0))

	c.SetBlendMode(gfx.Src)
	c.FillRect(gfx.Rect{W: 1, H: 1}, gfx.RGBA(0, 0, 255, 128))
	fmt.Println(c.Pixel(0, 0), c.Pixel(1, 0), c.Pixel(2, 0))
	// Output:
	// #0000ff80 #ff0000 #ff0000
	// #0000ff80 #00000000 #00000000
}
