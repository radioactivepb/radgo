package widget_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// A battery gauge, drawn by a function. To change what it shows, change
// what the function reads and call Invalidate.
func ExampleNewDrawing() {
	level := 0.75
	battery := widget.NewDrawing(64, 24, func(p *widget.Painter, r gfx.Rect) {
		p.StrokeRound(r, 4, 1, p.Theme.BorderStrong)
		fill := r.Inset(3)
		fill.W *= level
		p.FillRound(fill, 2, p.Theme.Accent)
	})
	battery.Label = "Battery at 75%" // what a screen reader says

	level = 0.5
	battery.Label = "Battery at 50%"
	battery.Invalidate()
	fmt.Println(battery.Width, battery.Height)
	// Output: 64 24
}
