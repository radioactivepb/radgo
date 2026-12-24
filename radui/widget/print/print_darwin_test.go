//go:build darwin

package print

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/mainloop"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
	"git.radon.win/radon/radgo/radui/window"
)

// AppKit needs the main thread, which package window's init locks the
// main goroutine to: the tests run on another one.
var mainQueue = make(chan func())

func TestMain(m *testing.M) {
	// No test may reach a printer.
	beforeRun = func(darwin.ID) error { return errors.New("print: test without a file to print to") }
	restore := keepUserSettings()
	done := make(chan int)
	go func() { done <- testutil.IsolatedRun(m) }()
	for {
		select {
		case f := <-mainQueue:
			f()
		case code := <-done:
			if !restore() {
				code = max(code, 1)
			}
			os.Exit(code)
		}
	}
}

// keepUserSettings keeps the user's print settings from the tests that
// open a panel (keepPrintSettings). The function it returns puts them back
// and reports whether it could.
func keepUserSettings() (restore func() bool) {
	if os.Getenv("RADUI_E2E") == "" {
		return func() bool { return true }
	}
	run := func(args ...string) ([]byte, error) {
		out, err := exec.Command("defaults", args...).Output()
		if err != nil {
			err = fmt.Errorf("defaults %q: %w", args, err)
		}
		return out, err
	}
	dir, err := os.MkdirTemp("", "radui-print-settings-")
	var back func() error
	if err == nil {
		back, err = keepPrintSettings(run, dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "print tests: cannot save the print settings, so none run:", err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "print tests: your print settings are saved in", dir)
	return func() bool {
		if err := back(); err != nil {
			fmt.Fprintf(os.Stderr, "print tests: could NOT put your print settings back, they are still in %s: %v\n", dir, err)
			return false
		}
		os.RemoveAll(dir)
		return true
	}
}

func TestPrintNoApp(t *testing.T) {
	if _, err := PDF(context.Background(), strings.NewReader("%PDF-"), nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err %v, want ErrUnavailable", err)
	}
}

func TestWindowNumberedRejects(t *testing.T) {
	for _, s := range []string{"", "macos:", "macos:x", "macos:-1", "macos:0", "windows:12", "macos:99999999999999999999"} {
		if w := windowNumbered(s); w != 0 {
			t.Errorf("windowNumbered(%q) = %#x, want 0", s, w)
		}
	}
}

// The tests below open real windows and the real print panel, and send
// the job to a PDF file. They need a logged-in session.

// testApp is an app with one window whose loop runs on the main thread.
type testApp struct {
	t      *testing.T
	loop   *mainloop.Loop
	win    *window.Window // only on the main thread
	other  *window.Window // keeps the app open when win closes; likewise
	parent string
	events []window.Event // only on the main thread
	gap    time.Duration  // the longest time between two turns of the loop
	left   chan struct{}
}

func startApp(t *testing.T) *testApp {
	t.Helper()
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	a := &testApp{t: t, left: make(chan struct{})}
	ready := make(chan error, 1)
	mainQueue <- func() {
		defer close(a.left)
		app := window.NewApp()
		defer app.Close()
		w, err := app.NewWindow(window.Options{Title: "radui print test", Width: 700, Height: 600})
		if err != nil {
			ready <- err
			return
		}
		o, err := app.NewWindow(window.Options{Title: "radui print test: other", Width: 200, Height: 150})
		if err != nil {
			ready <- err
			return
		}
		a.win, a.other, a.parent, a.loop = w, o, ParentOf(w), mainloop.Current()
		ready <- nil
		last := time.Now()
		for app.Running() {
			for ev := range app.PollTimeout(5 * time.Millisecond) {
				a.events = append(a.events, ev)
				if c, ok := ev.(window.CloseEvent); ok {
					c.Window.Close()
				}
			}
			for _, w := range []*window.Window{w, o} {
				if !w.Closed() && !w.FramePending() {
					w.Framebuffer().Clear(gfx.RGB(200, 220, 255))
					w.Present()
				}
			}
			a.gap = max(a.gap, time.Since(last))
			last = time.Now()
		}
	}
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.stop)
	time.Sleep(300 * time.Millisecond) // the window comes up
	if a.parent == "" {
		t.Fatal("ParentOf is empty for a window on the screen")
	}
	return a
}

func (a *testApp) stop() {
	a.loop.Do(context.Background(), func() {
		for _, w := range []*window.Window{a.win, a.other} {
			if !w.Closed() {
				w.Close()
			}
		}
	})
	select {
	case <-a.left:
	case <-time.After(20 * time.Second):
		a.t.Error("the app's loop did not end")
	}
}

// do runs f on the main thread.
func (a *testApp) do(f func()) {
	a.t.Helper()
	if err := a.loop.Do(context.Background(), f); err != nil {
		a.t.Error(err)
	}
}

// sheet waits for the window's sheet and returns it.
func (a *testApp) sheet() darwin.ID {
	a.t.Helper()
	var s darwin.ID
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		a.do(func() {
			if s = windowNumbered(a.parent).Send("attachedSheet"); s != 0 && !s.SendBool("isKeyWindow") {
				s = 0
			}
		})
		if s != 0 {
			time.Sleep(500 * time.Millisecond) // it slides in
			return s
		}
	}
	a.do(func() {
		name := func(w darwin.ID) string {
			return fmt.Sprintf("%q (%d)", w.Send("className").GoString(), w.SendUint("windowNumber"))
		}
		a.t.Logf("app active: %v, key window: %s", nsApp().SendBool("isActive"), name(nsApp().Send("keyWindow")))
		for w := windowNumbered(a.parent); w != 0; w = w.Send("attachedSheet") {
			a.t.Logf("window %s, visible: %v", name(w), w.SendBool("isVisible"))
		}
	})
	a.t.Fatal("no sheet came up as the key window")
	return 0
}

// needPrinter skips a test that presses the panel's Print button: AppKit
// turns it off when the system has no printer. The document goes to a
// file all the same.
func needPrinter(t *testing.T) {
	t.Helper()
	if os.Getenv("RADUI_E2E") == "" {
		return // startApp skips
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	if darwin.Class("NSPrinter").Send("printerNames").SendUint("count") == 0 {
		t.Skip("no printer is set up, so the panel's Print button is off")
	}
}

type result struct {
	setup *Setup
	err   error
}

// start prints on a goroutine of its own.
func start(f func() (*Setup, error)) chan result {
	c := make(chan result, 1)
	go func() {
		s, err := f()
		c <- result{s, err}
	}()
	return c
}

func (a *testApp) result(c chan result) result {
	a.t.Helper()
	select {
	case r := <-c:
		return r
	case <-time.After(60 * time.Second):
		buf := make([]byte, 1<<20)
		a.t.Fatalf("print did not return\n%s", buf[:runtime.Stack(buf, true)])
	}
	return result{}
}

// toFile sends the test's jobs to a file.
func toFile(t *testing.T) string {
	name := filepath.Join(t.TempDir(), "out.pdf")
	old := beforeRun
	t.Cleanup(func() { beforeRun = old })
	beforeRun = func(info darwin.ID) error {
		save := darwin.Global("NSPrintSaveJob")
		info.Send("setJobDisposition:", save)
		info.Send("dictionary").Send("setObject:forKey:",
			darwin.Class("NSURL").Send("fileURLWithPath:", darwin.String(name)), darwin.Global("NSPrintJobSavingURL"))
		if got := info.Send("jobDisposition").GoString(); got != save.GoString() {
			return fmt.Errorf("print: the job goes to %q, not to a file", got)
		}
		return nil
	}
	return name
}

// key sends this process a key press and release, which AppKit gives its
// key window: win, as the caller has seen. An NSEvent of the test's own
// making would not do. The text field that has the panel's keyboard drops
// one that comes from the event queue.
func key(win darwin.ID, code uint16, flags uint64) {
	if nsApp().Send("keyWindow") != win {
		panic("the panel is not the key window")
	}
	for _, down := range []uintptr{1, 0} {
		f := new(ffi.Frame).Int(0).Int(uintptr(code)).Int(down)
		if err := f.Call(darwin.Func("CGEventCreateKeyboardEvent")); err != nil {
			panic(err)
		}
		ev := f.R0
		call := func(name string, args ...uintptr) {
			f := new(ffi.Frame)
			for _, a := range args {
				f.Int(a)
			}
			if err := f.Call(darwin.Func(name)); err != nil {
				panic(err)
			}
		}
		call("CGEventSetFlags", ev, uintptr(flags))
		call("CGEventPostToPid", uintptr(os.Getpid()), ev)
		call("CFRelease", ev)
	}
}

const (
	codeReturn = 36
	codeEscape = 53
	codeQ      = 12
)

func (a *testApp) noKeys() {
	a.t.Helper()
	a.do(func() {
		for _, ev := range a.events {
			switch ev.(type) {
			case window.KeyEvent, window.TextEvent:
				a.t.Errorf("the window behind the sheet got %#v", ev)
			}
		}
	})
}

func TestPrintEscapeE2E(t *testing.T) {
	a := startApp(t)
	c := start(func() (*Setup, error) { return PDF(context.Background(), testPDF(t, 1), &Options{Parent: a.parent}) })
	s := a.sheet()
	a.do(func() { key(s, codeEscape, 0) })
	if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
		t.Fatalf("err %v, want ErrCancelled", r.err)
	}
	time.Sleep(300 * time.Millisecond)
	a.noKeys()
	a.do(func() {
		if a.win.Closed() || windowNumbered(a.parent).Send("attachedSheet") != 0 {
			t.Error("Escape closed the window, or left the sheet")
		}
	})
}

// The panel takes keys again after a sheet of its own, as Save as PDF is.
func TestPrintNestedSheetE2E(t *testing.T) {
	a := startApp(t)
	c := start(func() (*Setup, error) { return PDF(context.Background(), testPDF(t, 1), &Options{Parent: a.parent}) })
	s := a.sheet()
	var nested darwin.ID
	a.do(func() {
		nested = darwin.Class("NSWindow").Send("alloc").Send("initWithContentRect:styleMask:backing:defer:",
			darwin.Rect{Size: darwin.Size{W: 300, H: 120}}, uint64(1), uint64(2), false) // titled, buffered
		nested.Send("setReleasedWhenClosed:", false)
		s.Send("beginSheet:completionHandler:", nested, uintptr(0))
	})
	time.Sleep(time.Second)
	a.do(func() {
		if s.Send("attachedSheet") != nested {
			t.Error("the panel has no sheet")
		}
		s.Send("endSheet:", nested)
		nested.Send("orderOut:", darwin.ID(0))
		nested.Release()
	})
	if a.sheet() != s { // waits until it is the key window
		t.Fatal("another sheet came up")
	}
	a.do(func() { key(s, codeEscape, 0) })
	if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
		t.Fatalf("err %v, want ErrCancelled", r.err)
	}
	a.noKeys()
}

func TestPrintContextE2E(t *testing.T) {
	a := startApp(t)
	for _, parent := range []string{a.parent, ""} {
		a.do(func() { a.gap = 0 })
		ctx, cancel := context.WithCancel(context.Background())
		c := start(func() (*Setup, error) { return PDF(ctx, testPDF(t, 1), &Options{Parent: parent}) })
		if parent != "" {
			a.sheet()
			a.do(func() { a.gap = 0 }) // the first panel takes a while to make
		}
		time.AfterFunc(3*time.Second, cancel)
		r := a.result(c)
		a.do(func() {
			// Without a parent the panel's own loop runs.
			if stood := a.gap > time.Second; stood != (parent == "") {
				t.Errorf("parent %q: the app stood still for %v", parent, a.gap)
			}
		})
		if !errors.Is(r.err, context.Canceled) {
			t.Errorf("parent %q: err %v, want the context's", parent, r.err)
		}
		time.Sleep(700 * time.Millisecond) // the sheet slides out
		a.do(func() {
			if windowNumbered(a.parent).Send("attachedSheet") != 0 || nsApp().Send("modalWindow") != 0 {
				t.Errorf("parent %q: the panel is still open", parent)
			}
		})
	}
}

func TestPrintWindowClosedE2E(t *testing.T) {
	a := startApp(t)
	c := start(func() (*Setup, error) { return PDF(context.Background(), testPDF(t, 1), &Options{Parent: a.parent}) })
	a.sheet()
	a.do(func() { a.win.Close() })
	if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
		t.Fatalf("err %v, want ErrCancelled", r.err)
	}
	select {
	case <-a.left: // which cancels as well, so the above would prove nothing
		t.Fatal("the app ended with its other window open")
	default:
	}
}

// Closing the window while the document prints waits for it.
func TestPrintWindowClosedPrintingE2E(t *testing.T) {
	needPrinter(t)
	a := startApp(t)
	name := toFile(t)
	running := make(chan bool, 1)
	checkRun = func(_ darwin.ID, sheet bool) error { running <- sheet; return nil }
	t.Cleanup(func() { checkRun = nil })
	const pages = 400
	c := start(func() (*Setup, error) {
		return PDF(context.Background(), testPDF(t, pages), &Options{Parent: a.parent})
	})
	s := a.sheet()
	a.do(func() { key(s, codeReturn, 0) })
	select {
	case sheet := <-running:
		if !sheet {
			t.Error("the job did not run as a sheet")
		}
	case r := <-c:
		t.Fatalf("print returned %v before the job ran", r.err)
	case <-time.After(30 * time.Second):
		t.Fatal("Return in the panel did not start the job")
	}
	a.do(func() { a.win.Close() })
	if r := a.result(c); r.err != nil {
		t.Fatal(r.err)
	}
	checkPDF(t, name, pages, pdf.Size{})
}

func TestPrintQuitE2E(t *testing.T) {
	quitItem := func(sc window.Shortcut) []window.MenuItem {
		return []window.MenuItem{{Label: "File", Submenu: []window.MenuItem{
			{Label: "New", ID: 1},
			{Label: "Quit", ID: 2, Role: window.MenuRoleQuit, Shortcut: sc},
		}}}
	}
	for _, tc := range []struct {
		name  string
		menus []window.MenuItem
		click bool
	}{
		{"standard item", nil, false},
		{"own item", quitItem(window.Shortcut{}), false},
		{"own item and key", quitItem(window.Shortcut{Mods: window.ModSuper, Key: window.KeyQ}), false},
		{"own item clicked", quitItem(window.Shortcut{}), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := startApp(t)
			a.do(func() { a.win.SetMenu(tc.menus) })
			c := start(func() (*Setup, error) { return PDF(context.Background(), testPDF(t, 1), &Options{Parent: a.parent}) })
			s := a.sheet()
			a.do(func() {
				if !tc.click {
					key(s, codeQ, darwin.FlagCommand)
					return
				}
				menu := nsApp().Send("mainMenu").Send("itemAtIndex:", 0).Send("submenu")
				quit := menu.SendUint("numberOfItems") - 1
				if !menu.Send("itemAtIndex:", quit).SendBool("isEnabled") {
					t.Error("Quit is disabled")
				}
				menu.Send("performActionForItemAtIndex:", quit)
			})
			if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
				t.Fatalf("err %v, want ErrCancelled", r.err)
			}
			select {
			case <-a.left:
			case <-time.After(5 * time.Second):
				t.Fatal("Quit did not end the app")
			}
		})
	}
}

// Return in the panel is its Print button.
func TestPrintWidgetToFileE2E(t *testing.T) {
	needPrinter(t)
	a := startApp(t)
	name := toFile(t)
	first := macPrefs{copies: 1, orient: 2, paperW: pdf.A5.Width, paperH: pdf.A5.Height}.setup()
	c := start(func() (*Setup, error) {
		view := widget.NewMarkdownView("# Trip notes\n\n" + strings.Repeat("A paragraph of text to fill the page.\n\n", 60))
		return Widget(context.Background(), view, &Options{Parent: a.parent, Title: "Trip notes", Setup: first,
			PDF: &pdfexport.Options{PageNumbers: true}})
	})
	s := a.sheet()
	a.do(func() { key(s, codeReturn, 0) })
	r := a.result(c)
	if r.err != nil {
		t.Fatal(r.err)
	}
	t.Logf("setup %v %v", r.setup.Settings, r.setup.PageSetup)
	size, ok := r.setup.PageSize()
	if !ok || math.Abs(size.Width-pdf.A5.Height) > 2 || math.Abs(size.Height-pdf.A5.Width) > 2 {
		t.Errorf("paper %v %v, want A5 landscape", size, ok)
	}
	checkPDF(t, name, 0, size)
	a.noKeys()
}

// A long document must not stop the app for long.
func TestPrintLongPDFToFileE2E(t *testing.T) {
	needPrinter(t)
	a := startApp(t)
	name := toFile(t)
	// What prints is the operation's own copy of the settings.
	checkRun = func(op darwin.ID, sheet bool) error {
		if got := op.Send("printInfo").Send("jobDisposition").GoString(); got != darwin.Global("NSPrintSaveJob").GoString() {
			return fmt.Errorf("print: the operation goes to %q, not to a file", got)
		}
		if !sheet {
			t.Error("the job did not run as a sheet")
		}
		return nil
	}
	t.Cleanup(func() { checkRun = nil })
	const pages = 1000
	c := start(func() (*Setup, error) {
		return PDF(context.Background(), testPDF(t, pages), &Options{Parent: a.parent})
	})
	s := a.sheet()
	a.do(func() { a.gap = 0; key(s, codeReturn, 0) })
	began := time.Now()
	r := a.result(c)
	if r.err != nil {
		t.Fatal(r.err)
	}
	var gap time.Duration
	a.do(func() { gap = a.gap })
	took := time.Since(began)
	t.Logf("%d pages in %v; the app stood still for at most %v", pages, took, gap)
	// Closing the panel alone, as Escape does, takes AppKit a third of a
	// second.
	if gap > max(500*time.Millisecond, took/3) {
		t.Errorf("the app stood still for %v", gap)
	}
	checkPDF(t, name, pages, pdf.Size{})
	if out := os.Getenv("RADUI_PRINT_OUT"); out != "" {
		b, _ := os.ReadFile(name)
		os.WriteFile(filepath.Join(out, "long.pdf"), b, 0o600)
	}
}

// testPDF is a document of n A4 pages, each with its number.
func testPDF(t *testing.T, n int) *bytes.Reader {
	var b bytes.Buffer
	w := pdf.NewWriter(&b, nil)
	font := w.StandardFont(pdf.Helvetica)
	for i := range n {
		c := w.NewPage(pdf.A4)
		c.Text(font, 40, 72, 400, fmt.Sprintf("Page %d", i+1))
	}
	if err := w.Close(); err != nil {
		t.Error(err)
	}
	return bytes.NewReader(b.Bytes())
}

// checkPDF checks the file a job was sent to: its page count (0 for at
// least one), the size of its pages (zero for any) and that it has text.
func checkPDF(t *testing.T, name string, pages int, size pdf.Size) {
	t.Helper()
	r, err := pdf.OpenFile(name, nil)
	if err != nil {
		t.Error(err)
		return
	}
	defer r.Close()
	if n := r.NumPages(); n == 0 || pages != 0 && n != pages {
		t.Errorf("%d pages, want %d", n, pages)
		return
	}
	p, err := r.Page(0)
	if err != nil {
		t.Error(err)
		return
	}
	w, h := p.Size()
	text, _ := p.Text()
	t.Logf("%d pages of %.1fx%.1f pt; page 1 reads %.60q", r.NumPages(), w, h, text)
	if size != (pdf.Size{}) && (math.Abs(w-size.Width) > 2 || math.Abs(h-size.Height) > 2) {
		t.Errorf("page of %vx%v pt, want %v", w, h, size)
	}
	if !strings.Contains(text, "Page 1") && !strings.Contains(text, "Trip notes") {
		t.Errorf("page 1 reads %.200q", text)
	}
}
