//go:build unix

package portal

import (
	"context"
	"errors"
	"os"
)

const ifPrint = "org.freedesktop.portal.Print"

// PrintOptions configures PreparePrint and Print. Every field may be
// left zero, and a nil *PrintOptions is the same as a zero one.
type PrintOptions struct {
	// NotModal: don't block the parent window while a dialog is open.
	NotModal bool
	// AcceptLabel is the print dialog's accept button label, with an
	// optional _mnemonic (PreparePrint; Print portal version 2).
	AcceptLabel string
	// Settings and PageSetup are the print dialog's starting values
	// (PreparePrint only), usually a previous PrintSetup's maps passed
	// back unchanged; nil for the desktop's defaults. They are sent as
	// they are, so values must be types D-Bus can carry (see
	// dbus.SignatureOf): the strings and float64s the portal sends are.
	// KDE's backend writes "page-ranges" counted from 0 but reads them
	// counted from 1: add one to pass them back to it.
	Settings  map[string]any
	PageSetup map[string]any
	// Token is PrintSetup.Token from PreparePrint (Print only): the
	// portal then prints with that setup without asking again. Zero
	// makes the portal show its print dialog first.
	Token uint32
}

// PrintSetup is what the user chose in the print dialog. Keep it to
// print with (Token) and to start the next dialog from (Settings and
// PageSetup in PrintOptions).
type PrintSetup struct {
	// Settings are the print settings as the portal gave them: string
	// values under keys such as "printer", "n-copies", "orientation",
	// "paper-format", "duplex", "page-ranges" and "output-uri" (GTK's
	// print settings keys).
	Settings map[string]any
	// PageSetup is the page setup as the portal gave it: "Width",
	// "Height" and "MarginTop", "MarginBottom", "MarginLeft",
	// "MarginRight" as float64 millimetres, "Orientation" ("portrait",
	// "landscape", "reverse_portrait" or "reverse_landscape"), and the
	// paper's "PPDName", "Name" and "DisplayName" as strings. It may be
	// empty.
	PageSetup map[string]any
	// Token lets Print use this setup without showing the dialog again.
	Token uint32
}

func (o *PrintOptions) options() map[string]any {
	m := map[string]any{}
	if o.NotModal {
		m["modal"] = false
	}
	return m
}

// PreparePrint shows the print dialog, for the user to choose a printer,
// settings and page setup before the application lays out its pages.
// title is the dialog's title; parent identifies the window, as
// FileOptions.Parent does. It returns ErrCancelled when the user closes
// the dialog. Pass the result's Token to Print to print with it.
//
// Backends don't all take every option: KDE's (Plasma 5.27) ignores
// AcceptLabel, and its dialog may start from the printer's own paper
// rather than PageSetup's.
func (p *Portal) PreparePrint(ctx context.Context, parent, title string, opt *PrintOptions) (*PrintSetup, error) {
	if opt == nil {
		opt = &PrintOptions{}
	}
	opts := opt.options()
	if opt.AcceptLabel != "" {
		opts["accept_label"] = opt.AcceptLabel
	}
	settings, pageSetup := opt.Settings, opt.PageSetup
	if settings == nil {
		settings = map[string]any{}
	}
	if pageSetup == nil {
		pageSetup = map[string]any{}
	}
	res, err := p.request(ctx, ifPrint, "PreparePrint", "ssa{sv}a{sv}a{sv}", opts, parent, title, settings, pageSetup)
	if err != nil {
		return nil, err
	}
	token, ok := res["token"].(uint32)
	if !ok {
		return nil, errors.New("portal: print dialog returned no token")
	}
	s := &PrintSetup{Token: token}
	s.Settings, _ = res["settings"].(map[string]any)
	s.PageSetup, _ = res["page-setup"].(map[string]any)
	if s.Settings == nil {
		s.Settings = map[string]any{}
	}
	if s.PageSetup == nil {
		s.PageSetup = map[string]any{}
	}
	return s, nil
}

// Print prints the document doc, an open file the portal reads (a PDF
// is what desktops accept), passing the file itself so it works from
// inside a sandbox. With opt.Token from PreparePrint it prints with
// that setup; with none the portal shows its print dialog first. title
// names the print job; parent identifies the window, as
// FileOptions.Parent does. It returns when the job has been handed to
// the desktop, or ErrCancelled when the user closes the dialog.
//
// The portal reads doc from its current offset, which it shares with
// the caller (the descriptor itself is passed): seek doc to the start
// before printing a file just written, or one printed before. Print
// does not close doc. It needs a bus that can pass file descriptors,
// as a Unix-socket session bus can.
//
// Neither KDE's nor GTK's (GNOME's) backend applies the dialog's page
// ranges: write only the chosen pages into doc.
//
// KDE's backend (as of Plasma 5.27, and in its source to 6.7) returns
// lp's exit status where the portal expects a response code, and counts
// status 0 as a failure. Up to Plasma 6.3 a job CUPS took, like any
// failure of the backend's, is then ErrCancelled. From 6.4 it is
// ErrFailed, as are some real failures (no lp, no printer), and
// ErrCancelled means lp failed. No error here says for sure that nothing
// was printed. widget/print in radui sorts these out by the Plasma
// version.
func (p *Portal) Print(ctx context.Context, parent, title string, doc *os.File, opt *PrintOptions) error {
	if doc == nil {
		return errors.New("portal: Print needs a document")
	}
	if opt == nil {
		opt = &PrintOptions{}
	}
	opts := opt.options()
	if opt.Token != 0 {
		opts["token"] = opt.Token
	}
	_, err := p.request(ctx, ifPrint, "Print", "ssha{sv}", opts, parent, title, doc)
	return err
}
