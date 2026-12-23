package window_test

import (
	"image"
	"image/color"
	"log"

	"git.radon.win/radon/radgo/radui/window"
)

// An endless orbit drag in a 3D viewer: the right button locks the
// pointer, relative motion turns the view, and the release (or the
// lock ending on its own) stops it.
func ExampleWindow_LockPointer() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Viewer"})
	if err != nil {
		log.Fatal(err)
	}
	var yaw, pitch float64
	for app.Running() {
		for ev := range app.Poll() {
			switch e := ev.(type) {
			case window.ButtonEvent:
				if e.Button == window.ButtonRight && e.Pressed {
					w.LockPointer()
				} else if e.Button == window.ButtonRight {
					w.UnlockPointer()
				}
			case window.RelativeMotionEvent:
				yaw += e.DX * 0.3
				pitch += e.DY * 0.3
			case window.CloseEvent:
				w.Close()
			}
		}
		_, _ = yaw, pitch // redraw the view here
	}
}

// A brush cursor for an image editor: a circle the size of the brush,
// with its hot spot in the middle, made again when the size changes.
func ExampleApp_NewCursor() {
	app := window.NewApp()
	defer app.Close()
	w, err := app.NewWindow(window.Options{Title: "Paint"})
	if err != nil {
		log.Fatal(err)
	}
	var brush window.Cursor
	setBrush := func(diameter int) {
		img := image.NewNRGBA(image.Rect(0, 0, diameter+2, diameter+2))
		c := float64(diameter+2) / 2
		r := float64(diameter) / 2
		for y := range diameter + 2 {
			for x := range diameter + 2 {
				dx, dy := float64(x)+0.5-c, float64(y)+0.5-c
				if d := dx*dx + dy*dy; d <= (r+0.5)*(r+0.5) && d >= (r-0.5)*(r-0.5) {
					img.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 255})
				}
			}
		}
		cur, err := app.NewCursor(img, image.Pt(diameter/2+1, diameter/2+1))
		if err != nil {
			return // keep the old cursor
		}
		w.SetCursor(cur)
		app.ReleaseCursor(brush) // the previous size; ignored the first time
		brush = cur
	}
	setBrush(24)
}
