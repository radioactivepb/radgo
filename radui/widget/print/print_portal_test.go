//go:build unix && !darwin

package print

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/portal"
	"git.radon.win/radon/radgo/radui/internal/testfont/testtheme"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
)

const (
	printFakeName    = "org.freedesktop.portal.Desktop"
	printFakePath    = "/org/freedesktop/portal/desktop"
	printFakeIface   = "org.freedesktop.portal.Print"
	printFakeRequest = "org.freedesktop.portal.Request"
)

// printFakeCall is a Print portal call as the fake portal got it.
type printFakeCall struct {
	member, parent, title string
	opts                  map[string]any
	settings, pageSetup   map[string]any // PreparePrint
	doc                   []byte         // Print: what the passed file held
	docErr                error
	tmpFiles              []string // Print: names in TMPDIR meanwhile
}

// printFake is a fake xdg-desktop-portal with the Print interface. It
// never prints: Print reads the passed file and records it.
type printFake struct {
	bus     *dbus.Conn
	tmp     string
	mu      sync.Mutex
	calls   []printFakeCall
	cancel  string // "PreparePrint" or "Print": answer that call with cancelled
	noPrint bool   // answer the Print interface with UnknownMethod
	page    map[string]any
	// extra settings the dialog returns, and the code Print answers
	// with.
	extra     map[string]any
	printCode uint32
	// onPrepare, if set, runs while PreparePrint's dialog "shows",
	// before the fake answers it.
	onPrepare func()
}

// printFakeStart starts a private bus, a fake portal on it and a
// private TMPDIR, and returns the portal.
func printFakeStart(t *testing.T) *printFake {
	t.Helper()
	// The fake portal runs independently of the host desktop. A KDE
	// hint changes the meaning of Print response 1 from cancellation
	// to a printer result. Tests for KDE supply their own hints.
	t.Setenv("XDG_CURRENT_DESKTOP", "")
	t.Setenv("KDE_SESSION_VERSION", "")
	testutil.StartBus(t, testutil.SessionBusEnv)
	f := &printFake{tmp: t.TempDir(),
		page: map[string]any{"Width": 210.0, "Height": 297.0, "Orientation": "landscape", "Name": "iso_a4"}}
	t.Setenv("TMPDIR", f.tmp)
	bus, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	f.bus = bus
	if _, err := bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
		"RequestName", "su", false, printFakeName, uint32(4)); err != nil {
		t.Fatal(err)
	}
	go f.serve()
	return f
}

func (f *printFake) serve() {
	for {
		m, err := f.bus.Read()
		if err != nil {
			return
		}
		if m.Type != dbus.MethodCall {
			continue
		}
		if m.Iface != printFakeIface || (m.Member != "PreparePrint" && m.Member != "Print") {
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
			continue
		}
		f.mu.Lock()
		noPrint, cancel, page := f.noPrint, f.cancel, f.page
		f.mu.Unlock()
		if noPrint {
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
			continue
		}
		vs, err := m.Values()
		if err != nil || len(vs) < 4 {
			f.bus.ReplyError(m, "org.freedesktop.DBus.Error.InvalidArgs")
			continue
		}
		c := printFakeCall{member: m.Member}
		c.parent, _ = vs[0].(string)
		c.title, _ = vs[1].(string)
		if m.Member == "PreparePrint" {
			c.settings, _ = vs[2].(map[string]any)
			c.pageSetup, _ = vs[3].(map[string]any)
			c.opts, _ = vs[4].(map[string]any)
		} else {
			if doc, ok := vs[2].(*os.File); ok && doc != nil {
				c.doc, c.docErr = io.ReadAll(io.LimitReader(doc, 16<<20))
				doc.Close()
			} else {
				c.docErr = errors.New("no file received")
			}
			c.opts, _ = vs[3].(map[string]any)
			if ents, err := os.ReadDir(f.tmp); err == nil {
				for _, e := range ents {
					c.tmpFiles = append(c.tmpFiles, e.Name())
				}
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, c)
		f.mu.Unlock()
		token, _ := c.opts["handle_token"].(string)
		sender := strings.ReplaceAll(strings.TrimPrefix(m.Sender, ":"), ".", "_")
		handle := printFakePath + "/request/" + sender + "/" + token
		f.bus.ReplyValues(m, "o", handle)
		f.mu.Lock()
		onPrepare := f.onPrepare
		f.mu.Unlock()
		if onPrepare != nil && m.Member == "PreparePrint" {
			onPrepare()
		}
		code, res := uint32(0), map[string]any{}
		switch {
		case cancel == m.Member:
			code = 1
		case m.Member == "PreparePrint":
			settings := map[string]any{"printer": "fake", "n-copies": "2"}
			for k, v := range c.settings {
				settings[k] = v
			}
			f.mu.Lock()
			for k, v := range f.extra {
				settings[k] = v
			}
			f.mu.Unlock()
			res["settings"] = settings
			res["page-setup"] = page
			res["token"] = uint32(7)
		case m.Member == "Print":
			f.mu.Lock()
			code = f.printCode
			f.mu.Unlock()
		}
		f.bus.EmitValues(handle, printFakeRequest, "Response", "ua{sv}", code, res)
	}
}

func (f *printFake) printCalls() []printFakeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]printFakeCall(nil), f.calls...)
}

func printCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func printTheme(t *testing.T) *widget.Theme {
	t.Helper()
	th, err := testtheme.New(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

var printMediaBox = regexp.MustCompile(`/MediaBox\s*\[\s*0 0 ([0-9.]+) ([0-9.]+)\s*\]`)

// printPageBox is the first page's size in a PDF, or zeros.
func printPageBox(doc []byte) (w, h float64) {
	mb := printMediaBox.FindSubmatch(doc)
	if mb == nil {
		return 0, 0
	}
	w, _ = strconv.ParseFloat(string(mb[1]), 64)
	h, _ = strconv.ParseFloat(string(mb[2]), 64)
	return w, h
}

func TestPrintWidget(t *testing.T) {
	f := printFakeStart(t)
	view := widget.NewMarkdownView("# Trip\n\nPack the **tent**.\n")
	setup, err := Widget(printCtx(t), view, &Options{
		Parent: "x11:2a", Title: "Trip notes",
		PDF: &pdfexport.Options{Theme: printTheme(t)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if setup.Printer != "fake" || setup.Orientation != Landscape {
		t.Errorf("setup %+v", setup)
	}
	calls := f.printCalls()
	if len(calls) != 2 || calls[0].member != "PreparePrint" || calls[1].member != "Print" {
		t.Fatalf("calls %+v", calls)
	}
	prep, pr := calls[0], calls[1]
	if prep.parent != "x11:2a" || prep.title != "Print" || prep.opts["accept_label"] != "_Print" {
		t.Errorf("PreparePrint parent %q title %q opts %v", prep.parent, prep.title, prep.opts)
	}
	if pr.parent != "x11:2a" || pr.title != "Trip notes" || pr.opts["token"] != uint32(7) {
		t.Errorf("Print parent %q title %q opts %v", pr.parent, pr.title, pr.opts)
	}
	if pr.docErr != nil {
		t.Fatal(pr.docErr)
	}
	if !bytes.HasPrefix(pr.doc, []byte("%PDF-")) || !bytes.Contains(pr.doc[max(0, len(pr.doc)-64):], []byte("%%EOF")) {
		t.Fatalf("the portal got no whole PDF (%d bytes)", len(pr.doc))
	}
	if !bytes.Contains(pr.doc, []byte("Trip notes")) {
		t.Error("the PDF's title is not the job title")
	}
	// The dialog's paper, A4 landscape, is the page size.
	if w, h := printPageBox(pr.doc); math.Abs(w-841.89) > 0.01 || math.Abs(h-595.28) > 0.01 {
		t.Errorf("page %v x %v pt, want A4 landscape", w, h)
	}
	// The file was deleted before it was printed.
	if len(pr.tmpFiles) != 0 {
		t.Errorf("TMPDIR held %v while printing", pr.tmpFiles)
	}
	if ents, _ := os.ReadDir(f.tmp); len(ents) != 0 {
		t.Errorf("TMPDIR holds %d files after printing", len(ents))
	}
}

func TestPrintWidgetSizeAndStrings(t *testing.T) {
	f := printFakeStart(t)
	_, err := Widget(printCtx(t), widget.NewLabel("x"), &Options{
		PDF:     &pdfexport.Options{Theme: printTheme(t), Size: pdfLetter},
		Strings: Strings{Title: "Drucken", Print: "_Drucken", Document: "Dokument"},
		Setup:   &Setup{Copies: 3, Paper: Paper{Name: "na_letter"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := f.printCalls()
	if len(calls) != 2 {
		t.Fatalf("calls %+v", calls)
	}
	prep, pr := calls[0], calls[1]
	if prep.title != "Drucken" || prep.opts["accept_label"] != "_Drucken" || pr.title != "Dokument" {
		t.Errorf("titles %q %q, accept %v", prep.title, pr.title, prep.opts["accept_label"])
	}
	if prep.settings["n-copies"] != "3" || prep.pageSetup["Name"] != "na_letter" {
		t.Errorf("the dialog did not start from Setup: %v %v", prep.settings, prep.pageSetup)
	}
	// An explicit size wins over the dialog's paper.
	if w, h := printPageBox(pr.doc); w != 612 || h != 792 {
		t.Errorf("page %v x %v pt, want Letter", w, h)
	}
}

func TestPrintPDF(t *testing.T) {
	f := printFakeStart(t)
	doc := []byte("%PDF-1.7\nnot really a PDF, printed as it is\n%%EOF\n")
	if _, err := PDF(printCtx(t), bytes.NewReader(doc), nil); err != nil {
		t.Fatal(err)
	}
	calls := f.printCalls()
	if len(calls) != 2 || !bytes.Equal(calls[1].doc, doc) || calls[1].title != "Document" {
		t.Fatalf("calls %+v", calls)
	}
}

func TestPrintCancelled(t *testing.T) {
	for _, at := range []string{"PreparePrint", "Print"} {
		t.Run(at, func(t *testing.T) {
			f := printFakeStart(t)
			f.mu.Lock()
			f.cancel = at
			f.mu.Unlock()
			read := false
			_, err := PDF(printCtx(t), printReadFunc(func(p []byte) (int, error) {
				read = true
				return 0, io.EOF
			}), nil)
			if !errors.Is(err, ErrCancelled) {
				t.Fatalf("err %v, want ErrCancelled", err)
			}
			if n := len(f.printCalls()); at == "PreparePrint" && (n != 1 || read) {
				t.Errorf("cancelled in the dialog, but %d calls, document read %v", n, read)
			}
			if ents, _ := os.ReadDir(f.tmp); len(ents) != 0 {
				t.Errorf("TMPDIR holds %d files", len(ents))
			}
		})
	}
}

type printReadFunc func([]byte) (int, error)

func (r printReadFunc) Read(p []byte) (int, error) { return r(p) }

func TestPrintUnavailable(t *testing.T) {
	t.Run("no portal", func(t *testing.T) {
		testutil.StartBus(t, testutil.SessionBusEnv) // a bus where nobody owns the portal's name
		_, err := PDF(printCtx(t), strings.NewReader("%PDF-"), nil)
		if !errors.Is(err, ErrUnavailable) || !errors.Is(err, portal.ErrUnavailable) {
			t.Fatalf("err %v, want ErrUnavailable", err)
		}
	})
	t.Run("no bus", func(t *testing.T) {
		testutil.IsolateSession(t)
		_, err := Widget(printCtx(t), widget.NewLabel("x"), nil)
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err %v, want ErrUnavailable", err)
		}
	})
	t.Run("no Print interface", func(t *testing.T) {
		f := printFakeStart(t)
		f.mu.Lock()
		f.noPrint = true
		f.mu.Unlock()
		_, err := PDF(printCtx(t), strings.NewReader("%PDF-"), nil)
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err %v, want ErrUnavailable", err)
		}
	})
}

func TestPrintContext(t *testing.T) {
	f := printFakeStart(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PDF(ctx, strings.NewReader("%PDF-"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	if n := len(f.printCalls()); n != 0 {
		t.Errorf("%d portal calls after the context ended", n)
	}
}

// A context that ends while the dialog shows ends the call with its
// error, whether the portal's answer or the context comes first: the
// document is not read and nothing is printed, even when the user
// chose Print or Cancel.
func TestPrintContextDuringDialog(t *testing.T) {
	for _, cancelled := range []string{"", "PreparePrint"} {
		f := printFakeStart(t)
		ctx, cancel := context.WithCancel(context.Background())
		f.mu.Lock()
		f.onPrepare, f.cancel = cancel, cancelled
		f.mu.Unlock()
		read := false
		_, err := PDF(ctx, printReadFunc(func([]byte) (int, error) { read = true; return 0, io.EOF }), nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("answer %q: err %v, want context.Canceled", cancelled, err)
		}
		if read {
			t.Errorf("answer %q: the document was read after the context ended", cancelled)
		}
		for _, c := range f.printCalls() {
			if c.member == "Print" {
				t.Errorf("answer %q: printed after the context ended", cancelled)
			}
		}
	}
}

func TestPrintWriteError(t *testing.T) {
	f := printFakeStart(t)
	boom := errors.New("disk on fire")
	_, err := PDF(printCtx(t), printReadFunc(func([]byte) (int, error) { return 0, boom }), nil)
	if !errors.Is(err, boom) {
		t.Fatalf("err %v, want %v", err, boom)
	}
	if calls := f.printCalls(); len(calls) != 1 {
		t.Errorf("printed after the document failed: %+v", calls)
	}
	if ents, _ := os.ReadDir(f.tmp); len(ents) != 0 {
		t.Errorf("TMPDIR holds %d files", len(ents))
	}
}

// Neither backend passes the dialog's page ranges to the printer, so
// the document the portal gets holds only the chosen pages.
func TestPrintChosenPages(t *testing.T) {
	doc := pagesDoc(t, 3)
	for desktop, ranges := range map[string]string{"GNOME": "1-2", "KDE": "2-3"} {
		f := printFakeStart(t)
		t.Setenv("XDG_CURRENT_DESKTOP", desktop)
		// Both backends answer in ranges counted from 0.
		f.mu.Lock()
		f.extra = map[string]any{"print-pages": "ranges", "page-ranges": "1-2"}
		f.mu.Unlock()
		setup, err := PDF(printCtx(t), bytes.NewReader(doc), &Options{Setup: &Setup{Pages: []PageRange{{2, 3}}}})
		if err != nil {
			t.Fatal(err)
		}
		calls := f.printCalls()
		if len(calls) != 2 {
			t.Fatalf("%s: calls %+v", desktop, calls)
		}
		// KDE's backend reads them counted from 1.
		if got := calls[0].settings["page-ranges"]; got != ranges {
			t.Errorf("%s: the dialog was given %v, want %v", desktop, got, ranges)
		}
		if !reflect.DeepEqual(setup.Pages, []PageRange{{2, 3}}) {
			t.Errorf("%s: pages %v", desktop, setup.Pages)
		}
		if got := pagesTexts(t, calls[1].doc); !slices.Equal(got, []string{"page 2 200", "page 3 300"}) {
			t.Errorf("%s: printed %q", desktop, got)
		}
	}

	// Pages the document does not have print nothing.
	f := printFakeStart(t)
	f.mu.Lock()
	f.extra = map[string]any{"print-pages": "ranges", "page-ranges": "7"}
	f.mu.Unlock()
	if _, err := PDF(printCtx(t), bytes.NewReader(doc), nil); err != nil {
		t.Fatal(err)
	}
	if calls := f.printCalls(); len(calls) != 1 {
		t.Errorf("calls %+v", calls)
	}
}

// printKWin answers as KWin does, naming version.
func printKWin(t *testing.T, version string) {
	t.Helper()
	c, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.Export("/KWin", "org.kde.KWin", &dbus.Interface{Methods: map[string]dbus.Method{
		"supportInformation": {Out: "s", Call: func(*dbus.Message, []any) ([]any, error) {
			// The start of KWin 5.27.11's answer.
			return []any{"KWin Support Information:\n\nVersion\n=======\nKWin version: " + version +
				"\nQt Version: 5.15.13\n"}, nil
		}},
	}})
	if _, err := c.RequestName(context.Background(), "org.kde.KWin", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
}

// KDE's backend answers a job that lp took with "cancelled" up to Plasma
// 6.3 and with "failed" from 6.4, and the Print step there is never the
// user's cancel.
func TestPrintKDEAnswer(t *testing.T) {
	refused := portal.ErrFailed
	for _, c := range []struct {
		yes     string // how the settings say yes
		env     string // $KDE_SESSION_VERSION
		kwin    string // KWin's version; "" for no KWin
		code    uint32
		printed bool
		want    error
	}{
		{"yes", "5", "", 1, true, nil},
		{"yes", "5", "", 2, false, refused},
		{"yes", "6", "6.0.0", 1, true, nil},
		{"yes", "6", "6.3.6", 1, true, nil},
		{"yes", "6", "6.3.6", 2, false, refused},
		{"yes", "6", "6.4.0", 2, true, nil},
		{"yes", "6", "6.4.0", 1, false, refused},
		{"yes", "6", "6.10.1", 2, true, nil},
		{"yes", "6", "7.0.0", 2, false, refused},
		{"yes", "6", "7.0.0", 1, false, refused},
		{"yes", "7", "", 2, false, refused},
		{"yes", "6", "", 1, true, nil},
		{"yes", "6", "", 2, true, nil},
		{"yes", "6", "garbled", 2, true, nil},
		{"yes", "", "", 1, true, nil},
		{"yes", "", "6.4.0", 1, true, nil},
		{"true", "5", "", 1, false, ErrCancelled}, // GTK's
		{"true", "5", "", 2, false, portal.ErrFailed},
	} {
		t.Run(fmt.Sprintf("%s env=%s kwin=%s code=%d", c.yes, c.env, c.kwin, c.code), func(t *testing.T) {
			f := printFakeStart(t)
			t.Setenv("KDE_SESSION_VERSION", c.env)
			if c.kwin != "" {
				printKWin(t, c.kwin)
			}
			f.mu.Lock()
			f.extra, f.printCode = map[string]any{"collate": c.yes}, c.code
			f.mu.Unlock()
			setup, err := PDF(printCtx(t), strings.NewReader("%PDF-"), nil)
			if c.printed {
				if err != nil || setup == nil {
					t.Fatalf("%v, %v, want printed", setup, err)
				}
				return
			}
			if !errors.Is(err, c.want) || setup != nil {
				t.Fatalf("%v, %v, want %v", setup, err, c.want)
			}
			if c.yes == "yes" && errors.Is(err, ErrCancelled) {
				t.Errorf("KDE's refusal reads as the user's cancel: %v", err)
			}
		})
	}
}

// A KWin that does not answer leaves the version unknown.
func TestPrintKDEHungKWin(t *testing.T) {
	f := printFakeStart(t)
	t.Setenv("KDE_SESSION_VERSION", "6")
	kwin, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kwin.Close() })
	if _, err := kwin.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
		"RequestName", "su", false, "org.kde.KWin", uint32(4)); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.extra, f.printCode = map[string]any{"collate": "yes"}, 2
	f.mu.Unlock()
	if _, err := PDF(printCtx(t), strings.NewReader("%PDF-"), nil); err != nil {
		t.Fatal(err)
	}
}
