package pdfexport_test

import (
	"bytes"
	"fmt"
	"strings"

	"git.radon.win/radon/radlib-go/doc/pdf"
	"git.radon.win/radon/radui-go/widget"
	"git.radon.win/radon/radui-go/widget/pdfexport"
)

// Export a long note and use the Decorate hook, which is called once per
// page with the page count, to report how many pages the export made.
func ExampleOptions_pages() {
	src := strings.Repeat("A paragraph of plain text that wraps onto a line or two.\n\n", 150)
	view := widget.NewMarkdownView(src)
	var buf bytes.Buffer
	pages := 0
	err := pdfexport.Write(&buf, view, &pdfexport.Options{
		Size: pdf.A4,
		Decorate: func(c *pdf.Canvas, page, n int) {
			pages = n
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(pages > 1, bytes.HasPrefix(buf.Bytes(), []byte("%PDF-")))
	// Output: true true
}
