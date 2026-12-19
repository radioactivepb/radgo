package print_test

import (
	"context"
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/doc/pdf"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/pdfexport"
	"git.radon.win/radon/radui-go/v2/widget/print"
	"git.radon.win/radon/radui-go/v2/window"
)

// Print a Markdown note through the system print dialog, keeping the
// user's choices for the next time. Run it on a goroutine of its own:
// it waits for the user.
func ExampleWidget() {
	var last *print.Setup // the previous print's choices, nil at first
	th, err := widget.NewTheme(widget.Light)
	if err != nil {
		return
	}
	view := widget.NewMarkdownView("# Trip\n\nPack the **tent**.\n")
	setup, err := print.Widget(context.Background(), view, &print.Options{
		Title: "Trip notes",
		Setup: last,
		PDF:   &pdfexport.Options{Theme: th, PageNumbers: true},
	})
	switch {
	case errors.Is(err, print.ErrCancelled):
	case errors.Is(err, print.ErrUnavailable):
		fmt.Println("Printing is not available here; use Export as PDF.")
	case err != nil:
		fmt.Println(err)
	default:
		last = setup
	}
	_ = last
}

// Print a PDF the app already has, with translated dialog texts.
func ExamplePDF() {
	f, err := os.Open("invoice.pdf")
	if err != nil {
		return
	}
	defer f.Close()
	_, err = print.PDF(context.Background(), f, &print.Options{
		Title:   "Rechnung 2026-117",
		Strings: print.Strings{Title: "Drucken", Print: "_Drucken"},
	})
	if err != nil && !errors.Is(err, print.ErrCancelled) {
		fmt.Println(err)
	}
}

// The paper the user chose, as a PDF page size.
func ExampleSetup_PageSize() {
	s := &print.Setup{PageSetup: map[string]any{
		"Width": 215.9, "Height": 279.4, "Orientation": "landscape",
	}}
	size, ok := s.PageSize()
	fmt.Printf("%.0f x %.0f pt %v, Letter: %v\n", size.Width, size.Height, ok, pdf.Letter)
	// Output: 792 x 612 pt true, Letter: {612 792}
}

// Open the print dialog over the app's window: name the window on the
// UI goroutine, then print from a goroutine of its own.
func ExampleParentOf() {
	var win *window.Window // the app's window, from App.NewWindow
	parent := print.ParentOf(win)
	go func() {
		view := widget.NewMarkdownView("# Notes\n")
		_, err := print.Widget(context.Background(), view, &print.Options{Parent: parent})
		if err != nil && !errors.Is(err, print.ErrCancelled) {
			fmt.Println(err) // in an app: post it back to the UI goroutine
		}
	}()
}
