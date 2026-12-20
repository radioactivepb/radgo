package pdfexport_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/pdfexport"
)

// Print with no margin, no bookmarks and page numbers, scaling the widgets
// to 1 point per unit.
func ExampleOptions() {
	view := widget.NewMarkdownView("# Notes\n\nFirst page.\n")
	var f bytes.Buffer
	err := pdfexport.Write(&f, view, &pdfexport.Options{
		Margin:      -1, // negative: no margin
		Scale:       1,
		NoOutline:   true,
		PageNumbers: true,
		Info:        pdf.Info{Title: "Notes", Author: "Ada"},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(f.Len() > 0)
}

// A nil Options prints on A4 with the default margins and the built-in
// light theme.
func ExampleWrite_defaults() {
	var f bytes.Buffer
	if err := pdfexport.Write(&f, widget.NewMarkdownView("Hello."), nil); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(f.Len() > 0)
}
