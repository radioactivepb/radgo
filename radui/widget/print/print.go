// Package print prints through the desktop's own print dialog: a radui
// widget tree (laid out on pages by widget/pdfexport) or a PDF the app
// already has. The user picks the printer, copies, pages and paper in
// the system dialog; the document goes to the printer as a PDF.
//
// On Linux it uses the XDG desktop portal's Print interface (radlib's
// sys/portal), so it works the same inside and outside Flatpak: the
// portal shows the dialog (PreparePrint), then the document is handed
// over as an open file (Print). The PDF is written to a temporary file
// that is deleted before it is printed, so nothing is left behind.
//
// On Windows Widget shows the common print dialog (PrintDlgEx) and
// draws the pages through GDI: each page is painted as an image at the
// printer's resolution (up to 600 dpi), with the same page breaks as
// pdfexport. Windows has no PDF renderer to print a finished PDF with,
// so PDF returns ErrUnavailable there.
//
// On macOS it shows the system's print panel, as a sheet on the parent
// window, and PDFKit prints the document. The app goes on meanwhile,
// but stands still when there is no window to hang a sheet on: Parent is
// not set, or names a window that is minimized, hidden or closed.
// Closing the window while the document is on its way to the printer
// waits for that.
// This needs a running window.App, whose loop shows the panel: without
// one Widget and PDF return ErrUnavailable. "Save as PDF" in it works,
// and is not kept in Setup.
//
// The panel has a preview of the pages. For that the document is made
// before the panel opens, also when the user then cancels: PDF reads its
// document first, and Widget lays the content out for the paper the
// panel starts with, and again, on the calling goroutine, for each paper
// or orientation the user tries (each once, as long as it is among the
// last four). Options.PDF.Decorate is called for each of them. The
// preview keeps pages inside the printer's margins, so they can look a
// little smaller than they print. There is no preview when Widget has no
// window to hang the panel on, unless Options.PDF sets Size, and when
// another print panel with one is open. The panel starts in the
// orientation of the first page where the pages never change (PDF, or
// Options.PDF.Size), unless Setup names one.
//
// # Quick start
//
// Print a Markdown note from a goroutine of its own, since the call
// waits for the user. Name the parent window on the UI goroutine first:
//
//	parent := print.ParentOf(win) // on the UI goroutine
//	go func() {
//		th, _ := widget.NewTheme(widget.Light) // a theme of its own
//		view := widget.NewMarkdownView(src)    // a fresh widget, not one on screen
//		setup, err := print.Widget(ctx, view, &print.Options{
//			Parent: parent, Title: "Trip notes", Setup: last,
//			PDF: &pdfexport.Options{Theme: th, PageNumbers: true},
//		})
//		switch {
//		case errors.Is(err, print.ErrCancelled):
//		case errors.Is(err, print.ErrUnavailable):
//			// no print service: offer Export as PDF instead
//		case err != nil:
//			// show err
//		default:
//			last = setup // start the next dialog from these choices
//		}
//	}()
//
// The paper size the user picks in the dialog is the page size Widget
// lays the content out on, unless Options.PDF sets Size. PDF prints a
// finished PDF as it is.
//
// # Threading
//
// Widget and PDF block until the job has been handed to the desktop,
// the user cancels, or ctx ends. That closes the dialog; a document
// already on its way to the printer is still printed. Call them
// from a goroutine of their own, not the UI goroutine, and post the
// result back (App.Post or Root.Post). Widget lays content out and
// paints it on the calling goroutine, so, as for pdfexport.Write,
// content and Options.PDF.Theme must not be used by another goroutine
// meanwhile: give it a fresh widget tree and a theme of its own.
//
// # Status
//
// Experimental: new in 0.3, the API may change before it is marked
// stable. Linux (and other Unix systems with the XDG portal), macOS
// (new in 0.4) and Windows (Widget only) are implemented. On macOS the
// panel and printing are tested with real windows, but only to a file:
// no page has come out of a printer yet. The preview in the panel is
// new and has not run on a Mac yet. The portal path
// is tested against a fake portal on a private bus, including the PDF
// reaching it through the passed file; it has not run against a real
// xdg-desktop-portal or printer, so which settings a backend returns
// and how it treats the PDF are untested. The Windows path is
// untested: it builds and vets, and its page geometry, raster pages
// and the mapping between Setup and the printer's DEVMODE are tested
// on Linux, but the dialog, GDI printing and closing the dialog when
// ctx ends have not run on Windows. On Windows copies and collation are
// left to the printer driver, so a driver without multi-copy support
// prints one copy (the dialog disables Copies).
package print

import (
	"context"
	"errors"
	"io"
	"math"
	"runtime"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
	"git.radon.win/radon/radgo/radui/window"
)

var (
	// ErrUnavailable is returned when there is no print service: no
	// desktop portal, one without the Print interface, or on macOS no
	// open window.App. On Windows PDF always returns it. Apps usually offer to save a PDF instead.
	ErrUnavailable = errors.New("print: printing is not available")
	// ErrCancelled is returned when the user closes the print dialog
	// without printing.
	ErrCancelled = errors.New("print: cancelled by the user")
)

// Strings holds the text this package gives the print dialog. A field
// left empty keeps its English default, so an app sets only the ones it
// translates. New fields may be added later, always with an English
// default, so build a Strings with named fields.
type Strings struct {
	// Title is the print dialog's title: "Print".
	Title string
	// Print is the dialog's accept button, with its _mnemonic: "_Print".
	Print string
	// Document names the print job when neither Options.Title nor
	// Options.PDF.Info.Title does: "Document".
	Document string
}

var english = Strings{Title: "Print", Print: "_Print", Document: "Document"}

func (s Strings) filled() Strings {
	if s.Title == "" {
		s.Title = english.Title
	}
	if s.Print == "" {
		s.Print = english.Print
	}
	if s.Document == "" {
		s.Document = english.Document
	}
	return s
}

// Options configure Widget and PDF. A nil *Options is the same as a
// zero one.
type Options struct {
	// Parent identifies the app's window, so the dialog opens over it
	// as a modal dialog. ParentOf gives it for a window. For the portal
	// it is "x11:" and the X window id in hexadecimal, or "wayland:" and
	// an xdg-foreign handle; on Windows "windows:" and the HWND in
	// hexadecimal; on macOS "macos:" and the window number. Empty opens
	// the dialog on its own; on macOS the app then stands still until it
	// is answered, and while the job is handed over. When the parent
	// window closes on macOS the dialog goes too (ErrCancelled).
	Parent string
	// Title names the print job, as print queues show it. Empty means
	// PDF.Info.Title, then Strings.Document.
	Title string
	// PDF lays the pages out (Widget only): page size, margins, scale,
	// theme, page numbers. A zero Size means the paper the user chose in
	// the dialog (A4 if the dialog gave none); an empty Info.Title means
	// Title. On Windows a Size larger than the paper is scaled down to
	// fit, a Size over 14400 points a side is an error, and Decorate,
	// NoOutline, Resolution and the PDF's links do not apply (there is
	// no PDF).
	PDF *pdfexport.Options
	// Setup starts the dialog from earlier choices: the Setup a previous
	// Widget or PDF call returned. Nil means the desktop's defaults.
	Setup *Setup
	// Strings are the dialog's texts; empty fields are English.
	Strings Strings
}

// Setup is what the user chose in the print dialog: printer, copies,
// pages and paper. Pass it back in Options.Setup to start the next
// dialog with the same choices. Its maps are the portal's, as they came;
// their string and float64 values survive a round trip through JSON, so
// an app may keep them between runs. On Windows they are filled with
// the same keys from the printer's settings: Settings "printer",
// "n-copies", "collate", "orientation" and "duplex", and PageSetup
// "Width", "Height", "Orientation" and, for common papers, "Name". On
// macOS the same, with "print-pages" and "page-ranges" too, where
// several ranges become the one from the first to the last page.
type Setup struct {
	// Settings are the print settings: string values under GTK's print
	// settings keys, such as "printer", "n-copies", "page-ranges",
	// "duplex" and "orientation".
	Settings map[string]any
	// PageSetup is the paper: "Width" and "Height" (portrait, in
	// millimetres, float64), "Orientation" ("portrait", "landscape",
	// "reverse_portrait", "reverse_landscape"), margins and the paper's
	// names. It may be empty.
	PageSetup map[string]any
}

// Limits on the paper size PageSize accepts from the dialog, in
// millimetres: anything outside them is not a paper size.
const (
	minPaperMM = 10
	maxPaperMM = 10000
)

// PageSize is the size of the paper in s.PageSetup, in points, turned
// for a landscape orientation. ok is false when the setup holds no
// usable paper size (missing, not a number, or outside 10 mm to 10 m).
func (s *Setup) PageSize() (size pdf.Size, ok bool) {
	if s == nil {
		return pdf.Size{}, false
	}
	w, wok := s.PageSetup["Width"].(float64)
	h, hok := s.PageSetup["Height"].(float64)
	if !wok || !hok || !paperMM(w) || !paperMM(h) {
		return pdf.Size{}, false
	}
	size = pdf.Size{Width: w * 72 / 25.4, Height: h * 72 / 25.4}
	switch o, _ := s.PageSetup["Orientation"].(string); o {
	case "landscape", "reverse_landscape":
		if size.Width < size.Height {
			size.Width, size.Height = size.Height, size.Width
		}
	}
	return size, true
}

func paperMM(v float64) bool {
	return !math.IsNaN(v) && v >= minPaperMM && v <= maxPaperMM
}

// Widget shows the print dialog, lays content out on pages of the
// chosen paper with pdfexport (as images, with the same page breaks,
// on Windows), and prints them. It returns the user's
// choices for the next dialog, ErrCancelled when the user closes the
// dialog, ErrUnavailable when there is no print service, ctx's error
// when ctx ends, or an error from laying out the pages. content must be
// a fresh widget, not one shown in a window (see the Threading
// section).
func Widget(ctx context.Context, content widget.Widget, opt *Options) (*Setup, error) {
	if content == nil {
		return nil, errors.New("print: Widget needs content")
	}
	return run(ctx, opt, widgetJob(content, opt))
}

func widgetJob(content widget.Widget, opt *Options) job {
	fixed := opt != nil && opt.PDF != nil && opt.PDF.Size != (pdf.Size{})
	return job{content: content, fixed: fixed, write: func(setup *Setup, w io.Writer) error {
		var po pdfexport.Options
		if opt != nil && opt.PDF != nil {
			po = *opt.PDF
		}
		if po.Info.Title == "" && opt != nil {
			po.Info.Title = opt.Title
		}
		if po.Size == (pdf.Size{}) {
			if size, ok := setup.PageSize(); ok {
				po.Size = size
			}
		}
		return pdfexport.Write(w, content, &po)
	}}
}

// PDF shows the print dialog and prints the PDF read from doc as it is:
// the dialog's paper choice does not change its pages. It reads doc
// only after the user has chosen to print, except on macOS, where it
// reads all of doc before the dialog opens, for the preview. It returns
// as Widget does, or an error from reading doc.
func PDF(ctx context.Context, doc io.Reader, opt *Options) (*Setup, error) {
	if doc == nil {
		return nil, errors.New("print: PDF needs a document")
	}
	return run(ctx, opt, pdfJob(doc))
}

func pdfJob(doc io.Reader) job {
	return job{fixed: true, write: func(_ *Setup, w io.Writer) error {
		_, err := io.Copy(w, doc)
		return err
	}}
}

// job is what to print: write makes the PDF once the dialog has given
// the setup, and on macOS for the preview in it too; content is the
// widget for Widget (nil for PDF), which the Windows path paints as
// images instead. fixed says that write makes the same PDF for every
// setup.
type job struct {
	content widget.Widget
	fixed   bool
	write   func(*Setup, io.Writer) error
}

// ParentOf returns w's name for Options.Parent: its portal handle
// (window.Window.PortalHandle) on Linux and other Unix systems, its
// HWND on Windows, its window number on macOS, and "" for a nil or
// closed window. For a
// popup it names the popup's top-level window. Call it on the UI
// goroutine, like other Window methods, before starting the goroutine
// that prints.
func ParentOf(w *window.Window) string {
	if w == nil || w.Closed() {
		return ""
	}
	switch runtime.GOOS {
	case "windows":
		if h := w.Toplevel().Native(); h != 0 {
			return windowsParent(h)
		}
		return ""
	case "darwin", "ios":
		if v := w.Toplevel().Native(); v != 0 {
			return parentOfView(v)
		}
		return ""
	}
	return w.PortalHandle()
}

// jobTitle is the name of the print job.
func jobTitle(o *Options, s Strings) string {
	switch {
	case o.Title != "":
		return o.Title
	case o.PDF != nil && o.PDF.Info.Title != "":
		return o.PDF.Info.Title
	}
	return s.Document
}
