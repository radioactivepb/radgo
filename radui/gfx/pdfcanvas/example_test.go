package pdfcanvas_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/gfx/pdfcanvas"
)

// Anything that draws on a gfx.Canvas can draw a PDF page: paths stay
// vectors and text stays text. widget/pdfexport uses this to print
// widget trees.
func Example() {
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	doc := pdfcanvas.NewDocument(w)
	c := doc.NewCanvas(w.NewPage(pdf.A4), &pdfcanvas.Options{Origin: gfx.Point{X: 36, Y: 36}})
	c.Fill(gfx.NewPath().RoundRect(gfx.Rect{W: 200, H: 80}, 12), gfx.RGB(38, 112, 222))
	c.Stroke(gfx.NewPath().MoveTo(0, 100).LineTo(200, 100), gfx.StrokeStyle{Width: 1}, gfx.RGB(0, 0, 0))
	if err := w.Close(); err != nil {
		panic(err)
	}
	fmt.Println(bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")))
	// Output: true
}
