package pdfcanvas_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/doc/pdf"
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/gfx/pdfcanvas"
)

// A gradient cannot be a PDF vector paint, so it is rasterized and placed
// as an image; the page still holds the rest of the drawing as vectors.
func ExampleCanvas_gradient() {
	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, nil)
	doc := pdfcanvas.NewDocument(w)
	c := doc.NewCanvas(w.NewPage(pdf.A4), &pdfcanvas.Options{Origin: gfx.Point{X: 36, Y: 36}})
	grad := gfx.LinearGradient{
		Start: gfx.Point{X: 0, Y: 0},
		End:   gfx.Point{X: 200, Y: 0},
		Stops: []gfx.Stop{
			{Offset: 0, Color: gfx.RGB(38, 112, 222)},
			{Offset: 1, Color: gfx.RGB(255, 255, 255)},
		},
	}
	c.Fill(gfx.NewPath().RoundRect(gfx.Rect{W: 200, H: 80}, 12), grad)
	if err := w.Close(); err != nil {
		panic(err)
	}
	out := buf.Bytes()
	fmt.Println(bytes.HasPrefix(out, []byte("%PDF-")), bytes.HasSuffix(bytes.TrimSpace(out), []byte("%%EOF")))
	// Output: true true
}
