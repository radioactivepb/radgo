package gfx_test

import (
	"fmt"

	"git.radon.win/radon/radui-go/gfx"
)

// Draw on a Surface, the software canvas: a filled circle and a stroked
// line, then read pixels back.
func Example() {
	s := gfx.NewSurface(40, 20)
	s.FillRect(gfx.Rect{W: 40, H: 20}, gfx.RGB(255, 255, 255))
	s.Fill(gfx.NewPath().Circle(10, 10, 8), gfx.RGB(220, 40, 40))
	s.Stroke(gfx.NewPath().MoveTo(24, 10).LineTo(38, 10), gfx.StrokeStyle{Width: 2}, gfx.RGB(0, 0, 0))
	fmt.Println(s.At(10, 10))
	fmt.Println(s.At(30, 10))
	fmt.Println(s.At(30, 2))
	// Output:
	// {220 40 40 255}
	// {0 0 0 255}
	// {255 255 255 255}
}

// Transforms and clips nest with Save and Restore.
func ExampleCanvas_transform() {
	s := gfx.NewSurface(20, 20)
	s.Save()
	s.Translate(10, 0)
	s.ClipRect(gfx.Rect{W: 5, H: 20})
	s.FillRect(gfx.Rect{W: 20, H: 20}, gfx.RGB(0, 0, 255)) // only x 10 to 15 is painted
	s.Restore()
	fmt.Println(s.At(12, 5))
	fmt.Println(s.At(16, 5))
	// Output:
	// {0 0 255 255}
	// {0 0 0 0}
}
