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
	p, err := portal.OpenContext(ctx)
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
	err = p.Print(ctx, o.Parent, jobTitle(&o, str), doc, &portal.PrintOptions{Token: ps.Token})
	if err != nil {
		return nil, portalErr(ctx, err)
	}
	return setup, nil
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
