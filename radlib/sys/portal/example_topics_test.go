//go:build unix

package portal_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/portal"
)

// Ask where to save a file, with a file type filter.
func ExamplePortal_SaveFile() {
	ctx := context.Background()
	p, err := portal.Open(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	defer p.Close()
	res, err := p.SaveFile(ctx, &portal.FileOptions{
		Title:   "Save the picture",
		Filters: []portal.Filter{{Name: "PNG images", Patterns: []string{"*.png"}}},
	}, "picture.png", "")
	if err != nil {
		log.Print(err) // portal.ErrCancelled when the user closes the dialog
		return
	}
	fmt.Println(res.Paths)
}

// Keep the system from sleeping while something long runs.
func ExamplePortal_Inhibit() {
	ctx := context.Background()
	p, err := portal.Open(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	defer p.Close()
	release, err := p.Inhibit(ctx, "", portal.InhibitLogout, "Exporting video")
	if err != nil {
		log.Print(err)
		return
	}
	defer release()
	// ... do the work ...
}

// Open a link in the user's browser, and check the network first.
func ExamplePortal_OpenURI() {
	ctx := context.Background()
	p, err := portal.Open(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	defer p.Close()
	if ns, err := p.NetworkStatus(ctx); err == nil && !ns.Available {
		fmt.Println("offline")
		return
	}
	if err := p.OpenURI(ctx, "", "https://example.com/", false); err != nil {
		log.Print(err)
	}
}

// Show a file in its folder from inside a sandbox, with it selected
// where the file manager supports that.
func ExamplePortal_OpenDirectory() {
	ctx := context.Background()
	p, err := portal.Open(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	defer p.Close()
	f, err := os.Open("/home/me/Downloads/report.pdf")
	if err != nil {
		log.Print(err)
		return
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := p.OpenDirectory(ctx, "", f); err != nil {
		log.Print(err)
	}
}

// savedPrintSetup keeps the user's print choices between prints.
var savedPrintSetup *portal.PrintSetup

// Print a PDF the application made: ask for the printer and page setup
// first (starting from last time's choices), lay out the pages to fit
// it, then hand the file to the desktop.
func ExamplePortal_Print() {
	ctx := context.Background()
	p, err := portal.Open(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	defer p.Close()

	opt := &portal.PrintOptions{}
	if last := savedPrintSetup; last != nil {
		opt.Settings, opt.PageSetup = last.Settings, last.PageSetup
	}
	setup, err := p.PreparePrint(ctx, "", "Print report", opt)
	if err == portal.ErrCancelled {
		return
	}
	if err != nil {
		log.Print(err)
		return
	}
	width, _ := setup.PageSetup["Width"].(float64) // millimetres
	fmt.Println("laying out for a page", width, "mm wide")

	doc, err := os.Open("/tmp/report.pdf") // made for that page size
	if err != nil {
		log.Print(err)
		return
	}
	defer doc.Close()
	if err := p.Print(ctx, "", "report.pdf", doc, &portal.PrintOptions{Token: setup.Token}); err != nil && err != portal.ErrCancelled {
		log.Print(err)
	}
	savedPrintSetup = setup
}

// Let the user pick what to capture, then pick a colour from the screen.
// Package sys/screenshot decodes the file and works on every desktop.
func ExamplePortal_Screenshot() {
	ctx := context.Background()
	p, err := portal.Open(ctx)
	if err != nil {
		log.Print(err)
		return
	}
	defer p.Close()
	path, err := p.Screenshot(ctx, "", &portal.ScreenshotOptions{Interactive: true})
	if err != nil {
		log.Print(err) // portal.ErrCancelled when the user closes the dialog
		return
	}
	fmt.Println("the desktop saved the screenshot as", path)
	r, g, b, err := p.PickColor(ctx, "")
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Printf("picked %.2f %.2f %.2f\n", r, g, b)
}
