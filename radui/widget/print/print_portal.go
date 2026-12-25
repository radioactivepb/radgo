//go:build unix && !darwin

package print

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"git.radon.win/radon/radgo/radlib/sys/portal"
)

// run shows the portal's print dialog, has j.write make the document
// once the user has chosen, and prints it with the dialog's setup.
func run(ctx context.Context, opt *Options, j job) (*Setup, error) {
	var o Options
	if opt != nil {
		o = *opt
	}
	str := o.Strings.filled()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := portal.Open(ctx)
	if err != nil {
		return nil, portalErr(ctx, err)
	}
	defer p.Close()

	po := &portal.PrintOptions{AcceptLabel: str.Print}
	desktop := os.Getenv("XDG_CURRENT_DESKTOP")
	if o.Setup != nil {
		po.Settings, po.PageSetup = o.Setup.portal(kdeAsked(desktop, o.Setup))
	}
	ps, err := p.PreparePrint(ctx, o.Parent, str.Title, po)
	if err != nil {
		return nil, portalErr(ctx, err)
	}
	setup := setupFromPortal(ps.Settings, ps.PageSetup, kdeAsked(desktop, o.Setup))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, err := tempPDF(func(w io.Writer) error { return j.write(setup, w) })
	if err != nil {
		return nil, fmt.Errorf("print: %w", err)
	}
	defer doc.Close()
	if ranges := setup.pages(); len(ranges) > 0 {
		st, err := doc.Stat()
		if err != nil {
			return nil, fmt.Errorf("print: %w", err)
		}
		n, err := selectPages(doc, st.Size(), ranges)
		if err != nil {
			return nil, fmt.Errorf("print: cannot print only the chosen pages: %w", err)
		}
		if n == 0 {
			return setup, nil // none of them is in the document
		}
	}
	err = p.Print(ctx, o.Parent, jobTitle(&o, str), doc, &portal.PrintOptions{Token: ps.Token})
	if err != nil && !(kdeAnswered(ps.Settings, kdeAsked(desktop, o.Setup)) &&
		kdePrinted(err, os.Getenv("KDE_SESSION_VERSION"))) {
		return nil, portalErr(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return setup, nil
}

// kdePrinted reports whether err is what KDE's backend answers to a job
// that lp took: it reads lp's exit status 0 as a failure, and answers
// "cancelled" on Plasma 5 and "failed" on Plasma 6, where "cancelled"
// is lp's exit status 1, a real failure. version is
// $KDE_SESSION_VERSION. There is no dialog to cancel in this call.
func kdePrinted(err error, version string) bool {
	if errors.Is(err, portal.ErrFailed) {
		return true
	}
	return version != "6" && errors.Is(err, portal.ErrCancelled)
}

// portalErr turns the portal's errors into this package's. Once ctx
// has ended its error wins, even over an answer (such as the dialog's
// Cancel) that raced with it, as Widget's doc promises.
func portalErr(ctx context.Context, err error) error {
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	switch {
	case errors.Is(err, portal.ErrCancelled):
		return ErrCancelled
	case errors.Is(err, portal.ErrUnavailable):
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return fmt.Errorf("print: %w", err)
}

// tempPDF writes the document to a new temporary file that is already
// deleted, so nothing is left behind however the print ends, and
// returns it open at its start. The portal reads it through the file
// descriptor. The caller closes it.
func tempPDF(write func(io.Writer) error) (*os.File, error) {
	f, err := os.CreateTemp("", "radui-print-*.pdf")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	bw := bufio.NewWriterSize(f, 64<<10)
	err = write(bw)
	if err == nil {
		err = bw.Flush()
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
