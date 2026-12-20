package pdfcanvas_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/pdfcanvas"
)

// Save and Restore bracket changes to the transform and clip, as on any
// gfx.Canvas.
func ExampleCanvas_Save() {
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	c := pdfcanvas.NewDocument(w).NewCanvas(w.NewPage(pdf.A4), nil)

	c.Save()
	c.Translate(100, 100)
	c.ClipRect(gfx.Rect{W: 50, H: 50})
	c.FillRect(gfx.Rect{W: 200, H: 200}, gfx.RGB(200, 40, 40))
	c.Restore()
	c.FillRect(gfx.Rect{W: 20, H: 20}, gfx.RGB(0, 0, 0)) // back at the page origin

	if err := w.Close(); err != nil {
		panic(err)
	}
	fmt.Println(bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")))
	// Output: true
}

// Options.Width and Options.Height limit the drawable area, and Resolution
// sets how many device pixels make a point.
func ExampleOptions() {
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	c := pdfcanvas.NewDocument(w).NewCanvas(w.NewPage(pdf.A4), &pdfcanvas.Options{
		Resolution: 2,
		Origin:     gfx.Point{X: 36, Y: 36},
		Width:      200,
		Height:     100,
	})
	pw, ph := c.Size()
	fmt.Println(pw, ph)
	if err := w.Close(); err != nil {
		panic(err)
	}
}
