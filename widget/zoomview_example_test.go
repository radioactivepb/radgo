package widget_test

import (
	"fmt"
	"image"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/widget"
)

// An image viewer: the wheel zooms, a status label follows the user's
// zoom, and a click reports the image pixel under the pointer.
func ExampleNewZoomView() {
	view := widget.NewZoomView()
	view.SetImage(image.NewRGBA(image.Rect(0, 0, 4000, 3000))) // the decoded photo
	view.WheelZooms = true
	view.PixelGrid = true
	view.Label = "Photo"
	view.Grow = 1

	status := widget.NewLabel("Fit")
	view.OnChange = func() { // the user zoomed or panned
		status.SetText(fmt.Sprintf("%.0f%%", view.Zoom()*100))
	}

	// "Next photo": show it whole again (SetImage keeps a zoomed view).
	next := func(img image.Image) {
		view.SetImage(img)
		view.SetFit(widget.FitContain)
		status.SetText("Fit")
	}
	_ = next

	// Hit testing: which image pixel is at a point of the widget.
	pixelAt := func(p gfx.Point) (x, y int) {
		c := view.ViewToContent(p)
		return int(c.X), int(c.Y)
	}
	_ = pixelAt
	_ = widget.Column(view, status)
}

// A drawing the app paints itself, in its own units, with an overlay
// placed through ContentToView.
func ExampleZoomView_SetCanvas() {
	view := widget.NewZoomView()
	view.SetCanvas(widget.Size{W: 297, H: 210}, func(p *widget.Painter, visible gfx.Rect) {
		// Millimetres of an A4 sheet; the painter's transform does the
		// zoom, so a 0.5 mm line stays 0.5 mm at every zoom.
		p.Fill(gfx.Rect{W: 297, H: 210}, gfx.RGB(255, 255, 255))
		p.Fill(gfx.Rect{X: 20, Y: 20, W: 100, H: 0.5}, gfx.RGB(0, 0, 0))
	})
	view.SetZoom(4)                         // four logical pixels per millimetre
	view.SetCenter(gfx.Point{X: 20, Y: 20}) // the line's start in the middle
	fmt.Println(view.Zoom(), view.Center())
	// Output:
	// 4 {20 20}
}
