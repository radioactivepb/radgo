//go:build unix && !darwin

package print

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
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
	if kdeAnswered(ps.Settings, kdeAsked(desktop, o.Setup)) {
		err = kdeResult(ctx, p.Bus(), err)
	}
	if err != nil {
		return nil, portalErr(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return setup, nil
}

// kdeResult is what err, the answer to the Print step, means where KDE's
// backend gave it: nil for a job that lp took. The user has confirmed
// the dialog by then, so "cancelled" is never the user's: it comes back
// as a refused job, which callers do not ignore as they do ErrCancelled.
func kdeResult(ctx context.Context, bus *dbus.Client, err error) error {
	cancelled := errors.Is(err, portal.ErrCancelled)
	if !cancelled && !errors.Is(err, portal.ErrFailed) {
		return err
	}
	major, minor := plasmaVersion(ctx, bus)
	switch {
	case kdePrinted(err, major, minor):
		return nil
	case cancelled:
		return fmt.Errorf("the print system refused the job: %w", portal.ErrFailed)
	}
	return err
}

// kdePrinted reports whether err is what KDE's backend answers to a job
// that lp took. Its Print returns lp's exit status where the portal
// expects a response code, and counts 0 as a failure. Up to Plasma 6.3
// every failure is then 1 ("cancelled"), lp's success among them. From
// 6.4 on a success is 2 ("failed") and 1 is lp's exit status 1, a real
// failure. Plasma 7 is taken to be fixed. A major version of 0 means the
// version is unknown, and both answers count as printed.
func kdePrinted(err error, major, minor int) bool {
	cancelled, failed := errors.Is(err, portal.ErrCancelled), errors.Is(err, portal.ErrFailed)
	switch {
	case major == 0:
		return cancelled || failed
	case major < 6, major == 6 && minor < 4:
		return cancelled
	case major == 6:
		return failed
	}
	return false
}

// plasmaVersion is the running Plasma's version, or zeros when it cannot
// be told. $KDE_SESSION_VERSION is "6" for all of Plasma 6, where the
// minor version matters, so KWin is asked for it: a Flatpak sandbox
// without access to KWin gets no answer.
func plasmaVersion(ctx context.Context, bus *dbus.Client) (major, minor int) {
	env := os.Getenv("KDE_SESSION_VERSION")
	if env != "6" {
		major, _ = strconv.Atoi(env)
		return major, 0
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	vs, err := bus.Call(ctx, "org.kde.KWin", "/KWin", "org.kde.KWin", "supportInformation", "")
	if err != nil || len(vs) != 1 {
		return 0, 0
	}
	info, _ := vs[0].(string)
	_, v, _ := strings.Cut(info, "\nKWin version: ")
	a, rest, _ := strings.Cut(v, ".")
	b, _, _ := strings.Cut(rest, ".")
	major, aerr := strconv.Atoi(a)
	minor, berr := strconv.Atoi(b)
	if aerr != nil || berr != nil {
		return 0, 0
	}
	return major, minor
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
