package pdfexport_test

import (
	"image/color"
	"os"

	"git.radon.win/radon/radlib-go/doc/pdf"
	"git.radon.win/radon/radui-go/widget"
	"git.radon.win/radon/radui-go/widget/pdfexport"
)

// Print a Markdown note to a PDF with page numbers and a header line on
// every page.
func ExampleWrite() {
	view := widget.NewMarkdownView("# Trip\n\nPack the **tent**.\n")
	f, err := os.Create("trip.pdf")
	if err != nil {
		return
	}
	defer f.Close()
	err = pdfexport.Write(f, view, &pdfexport.Options{
		Size: pdf.Letter, PageNumbers: true,
		Info: pdf.Info{Title: "Trip"},
		Decorate: func(c *pdf.Canvas, page, pages int) {
			c.SetStrokeColor(color.Gray{Y: 180})
			c.SetLineWidth(0.5)
			c.MoveTo(54, 40)
			c.LineTo(c.Size().Width-54, 40)
			c.Stroke()
		},
	})
	if err != nil {
		return
	}
}
