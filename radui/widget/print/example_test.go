package print_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
	"git.radon.win/radon/radgo/radui/widget/print"
	"git.radon.win/radon/radgo/radui/window"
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
	s := &print.Setup{
		Paper:       print.Paper{Name: "na_letter", Width: 215.9, Height: 279.4},
		Orientation: print.Landscape,
	}
	size, ok := s.PageSize()
	fmt.Printf("%.0f x %.0f pt %v, Letter: %v\n", size.Width, size.Height, ok, pdf.Letter)
	// Output: 792 x 612 pt true, Letter: {612 792}
}

// Keep the user's choices between runs, and change one before the next
// print.
func ExampleSetup() {
	saved, err := json.Marshal(&print.Setup{Printer: "Office", Copies: 2, Duplex: print.LongEdge})
	if err != nil {
		return
	}
	fmt.Println(string(saved))

	var last print.Setup
	if err := json.Unmarshal(saved, &last); err != nil {
		return
	}
	last.Copies = 1
	fmt.Println(last.Printer, last.Copies, last.Duplex)
	// Output:
	// {"printer":"Office","copies":2,"duplex":"long-edge"}
	// Office 1 long-edge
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
