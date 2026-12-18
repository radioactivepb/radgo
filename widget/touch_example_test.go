package widget_test

import (
	"fmt"
	"image"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A photo the user can pinch to zoom, with two fingers on a touchscreen
// or a touchpad. SetZoom zooms from code, for zoom buttons.
func ExampleImage_zoomable() {
	photo := widget.NewImage(image.NewRGBA(image.Rect(0, 0, 640, 480)))
	photo.Zoomable = true
	photo.SetZoom(2)
	fmt.Println(photo.Zoom())
	photo.SetZoom(100) // at most MaxZoom
	fmt.Println(photo.Zoom())
	// Output:
	// 2
	// 8
}
