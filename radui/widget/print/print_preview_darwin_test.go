//go:build darwin

package print

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
)

// Tests of the preview in the print panel. With RADUI_PRINT_OUT set to a
// directory they save pictures of the panel there, and with
// RADUI_PRINT_HOLD set to a duration, such as 60s, the panel stays open
// that long for a person to try it.

func currentOp() darwin.ID {
	return darwin.Class("NSPrintOperation").Send("currentOperation")
}

// watchPreview returns a channel that gets the page count and the size
// of the first page each time the preview has a document or new pages.
func watchPreview(t *testing.T) chan shownPages {
	c := make(chan shownPages, 64)
	onPreview = func(doc darwin.ID) {
		c <- shownPages{int(doc.SendUint("pageCount")),
			doc.Send("pageAtIndex:", 0).SendRect("boundsForBox:", cropBox).Size,
			doc.Send("pageAtIndex:", 0).Send("string").GoString()}
	}
	t.Cleanup(func() { onPreview = nil })
	return c
}

type shownPages struct {
	n    int
	size darwin.Size
	text string
}

func (a *testApp) pages(c chan shownPages) shownPages {
	a.t.Helper()
	select {
	case p := <-c:
		return p
	case <-time.After(20 * time.Second):
		a.t.Fatal("the preview got no pages")
	}
	return shownPages{}
}

// hold keeps the panel open for a person, if asked to.
func hold(t *testing.T) {
	if d, err := time.ParseDuration(os.Getenv("RADUI_PRINT_HOLD")); err == nil {
		t.Logf("the panel stays open for %v", d)
		time.Sleep(d)
	}
}

// picture is a picture of win as it is on the screen, or nil. A program
// may take one of its own windows without the user's permission.
func (a *testApp) picture(win darwin.ID, name string) *image.RGBA {
	a.t.Helper()
	var data []byte
	a.do(func() {
		var rep darwin.ID
		if fn := darwin.Func("CGWindowListCreateImage"); fn != 0 {
			f := new(ffi.Frame)
			for _, v := range []float64{math.Inf(1), math.Inf(1), 0, 0} { // CGRectNull: the window's own
				if runtime.GOARCH == "arm64" {
					f.Float(v)
				} else {
					f.Stack(uintptr(math.Float64bits(v)))
				}
			}
			f.Int(1 << 3).Int(uintptr(win.SendUint("windowNumber"))).Int(1) // this window; without its shadow
			if err := f.Call(fn); err != nil {
				a.t.Error(err)
			} else if cg := f.R0; cg != 0 {
				rep = darwin.Class("NSBitmapImageRep").Send("alloc").Send("initWithCGImage:", cg).Send("autorelease")
				ffi.Call(darwin.Func("CGImageRelease"), cg)
			}
		}
		if rep == 0 { // what the views draw, without what another process does
			a.t.Log("no picture from the window server")
			view := win.Send("contentView")
			r := view.SendRect("bounds")
			rep = view.Send("bitmapImageRepForCachingDisplayInRect:", r)
			view.Send("cacheDisplayInRect:toBitmapImageRep:", r, rep)
		}
		d := rep.Send("representationUsingType:properties:", uint64(4), darwin.Class("NSDictionary").Send("dictionary")) // PNG
		if n := int(d.SendUint("length")); n > 0 {
			p := uintptr(d.Send("bytes"))
			data = append(data, unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(nil), p)), n)...)
		}
	})
	if len(data) == 0 {
		a.t.Log("no picture of the panel")
		return nil
	}
	if out := os.Getenv("RADUI_PRINT_OUT"); out != "" {
		if err := os.WriteFile(filepath.Join(out, name+".png"), data, 0o600); err != nil {
			a.t.Error(err)
		}
	}
	img, err := png.Decode(strings.NewReader(string(data)))
	if err != nil {
		a.t.Error(err)
		return nil
	}
	rgba := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
	draw.Draw(rgba, rgba.Rect, img, img.Bounds().Min, draw.Src)
	return rgba
}

// changedPart is the part of the pixels that differ clearly between p
// and q; 1 if they have different sizes.
func changedPart(p, q *image.RGBA) float64 {
	if p.Rect != q.Rect {
		return 1
	}
	n := 0
	for i := 0; i < len(p.Pix); i += 4 {
		for c := range 3 {
			if d := int(p.Pix[i+c]) - int(q.Pix[i+c]); d > 24 || d < -24 {
				n++
				break
			}
		}
	}
	return float64(n) / float64(len(p.Pix)/4)
}

// checkOp checks that the operation the panel shows draws what p says:
// PDFKit's view might keep the pages it was made with.
func (a *testApp) checkOp(p shownPages) {
	a.t.Helper()
	a.do(func() {
		op := currentOp()
		if op == 0 {
			a.t.Error("the panel is open with a preview and no operation")
			return
		}
		view := op.Send("view")
		var r darwin.Range
		if !view.SendBool("knowsPageRange:", unsafe.Pointer(&r)) {
			a.t.Logf("%s does not know its pages", view.Send("className").GoString())
			return
		}
		a.t.Logf("%s has pages %+v on %+v, page 1 at %+v", view.Send("className").GoString(), r,
			op.Send("printInfo").SendSize("paperSize"), view.SendRect("rectForPage:", 1))
		if int(r.Len) != p.n {
			a.t.Errorf("the operation has %d pages, the document %d", r.Len, p.n)
		}
	})
}

func near(s darwin.Size, w, h float64) bool { return math.Abs(s.W-w) < 2 && math.Abs(s.H-h) < 2 }

// The preview shows the widget for the panel's paper, follows a change
// of paper and orientation, and the job is the document it showed last.
func TestPrintPreviewFollowsE2E(t *testing.T) {
	a := startApp(t)
	name := toFile(t)
	shown := watchPreview(t)
	laid := 0
	first := macPrefs{copies: 1, orient: 1, paperW: pdf.A4.Width, paperH: pdf.A4.Height}.setup()
	c := start(func() (*Setup, error) {
		view := widget.NewMarkdownView("# Trip notes\n\n" + strings.Repeat("A paragraph of text to fill the page.\n\n", 200))
		return Widget(context.Background(), view, &Options{Parent: a.parent, Title: "Trip notes", Setup: first,
			PDF: &pdfexport.Options{PageNumbers: true, Decorate: func(_ *pdf.Canvas, page, _ int) {
				if page == 1 {
					laid++
				}
			}}})
	})
	s := a.sheet()
	p := a.pages(shown)
	if !near(p.size, pdf.A4.Width, pdf.A4.Height) || !strings.Contains(p.text, "Trip notes") {
		t.Errorf("the panel opened with %+v, want A4 with the title", p)
	}
	a.do(func() {
		if o := currentOp().Send("printPanel").SendUint("options"); o&panelPreview == 0 {
			t.Errorf("the panel's options are %#x, with no preview", o)
		}
	})
	time.Sleep(2 * time.Second) // it draws
	before := a.picture(s, "preview-a4")
	a.checkOp(p)
	hold(t)

	set := func(f func(info darwin.ID)) shownPages {
		t.Helper()
		for len(shown) > 0 {
			<-shown
		}
		a.do(func() {
			acc := currentOp().Send("printPanel").Send("accessoryControllers").Send("firstObject")
			info := acc.Send("representedObject")
			if info == 0 {
				t.Log("the accessory has no NSPrintInfo")
				info = currentOp().Send("printInfo")
			}
			f(info)
		})
		return a.pages(shown)
	}
	a5 := set(func(info darwin.ID) {
		info.Send("setPaperSize:", darwin.Size{W: pdf.A5.Width, H: pdf.A5.Height})
	})
	if !near(a5.size, pdf.A5.Width, pdf.A5.Height) || a5.n <= p.n {
		t.Errorf("on A5 the preview has %d pages of %v, on A4 %d", a5.n, a5.size, p.n)
	}
	time.Sleep(2 * time.Second)
	after := a.picture(s, "preview-a5")
	a.checkOp(a5)
	if before != nil && after != nil {
		part := changedPart(before, after)
		t.Logf("%.2f%% of the panel changed with the paper", part*100)
		if part < 0.002 {
			t.Error("the panel did not draw the new pages")
		}
	}

	turned := set(func(info darwin.ID) { info.Send("setOrientation:", orientLandscape) })
	if !near(turned.size, pdf.A5.Height, pdf.A5.Width) {
		t.Errorf("turned, the preview has pages of %v, want A5 landscape", turned.size)
	}
	time.Sleep(2 * time.Second)
	a.picture(s, "preview-a5-landscape")
	a.checkOp(turned)

	printers := false
	a.do(func() { printers = darwin.Class("NSPrinter").Send("printerNames").SendUint("count") > 0 })
	if !printers {
		t.Log("no printer is set up, so the panel's Print button is off: no job")
		a.do(func() { key(s, codeEscape, 0) })
		if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
			t.Fatalf("err %v, want ErrCancelled", r.err)
		}
	} else {
		a.do(func() { key(s, codeReturn, 0) })
		r := a.result(c)
		if r.err != nil {
			t.Fatal(r.err)
		}
		checkPDF(t, name, turned.n, pdf.Size{Width: pdf.A5.Height, Height: pdf.A5.Width})
	}
	if laid != 3 {
		t.Errorf("laid out %d times for 3 papers", laid)
	}
	a.do(func() {
		if currentOp() != 0 {
			t.Error("an operation is left behind")
		}
	})
	a.noKeys()
}

// PDF's preview has the document's own pages, and a long one does not
// stop the app.
func TestPrintPreviewPDFE2E(t *testing.T) {
	a := startApp(t)
	shown := watchPreview(t)
	const pages = 1000
	doc := testPDF(t, pages)
	c := start(func() (*Setup, error) { return PDF(context.Background(), doc, &Options{Parent: a.parent}) })
	s := a.sheet()
	p := a.pages(shown)
	if p.n != pages || !strings.Contains(p.text, "Page 1") {
		t.Errorf("the preview has %d pages, the first reads %q", p.n, p.text)
	}
	time.Sleep(2 * time.Second)
	a.do(func() {
		t.Logf("the app stood still for at most %v while the panel came up", a.gap)
		a.gap = 0
	})
	time.Sleep(2 * time.Second)
	a.do(func() {
		if a.gap > time.Second {
			t.Errorf("the app stood still for %v with the panel open", a.gap)
		}
		if n := currentOp().Send("printPanel").Send("accessoryControllers").SendUint("count"); n != 0 {
			t.Errorf("%d accessories for pages that never change", n)
		}
	})
	a.picture(s, "preview-pdf")
	a.checkOp(p)
	hold(t)
	a.do(func() { key(s, codeEscape, 0) })
	if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
		t.Fatalf("err %v, want ErrCancelled", r.err)
	}
	a.do(func() {
		if currentOp() != 0 {
			t.Error("an operation is left behind")
		}
	})
}

// The panel starts as Setup says, or without one as the system does,
// though the user's last job was otherwise: its orientation, its paper
// and the preview's agree.
func TestPrintPreviewStartsAsSetupE2E(t *testing.T) {
	a := startApp(t)
	shown := watchPreview(t)
	var system uint64
	a.do(func() {
		system = darwin.Class("NSPrintInfo").Send("sharedPrintInfo").SendUint("orientation")
	})
	for _, tc := range []struct {
		name   string
		setup  *Setup
		orient uint64
	}{
		{"no-setup", nil, system},
		{"a4-portrait", macPrefs{orient: 1, paperW: pdf.A4.Width, paperH: pdf.A4.Height}.setup(), orientPortrait},
		{"a5-landscape", macPrefs{orient: 2, paperW: pdf.A5.Width, paperH: pdf.A5.Height}.setup(), orientLandscape},
	} {
		for len(shown) > 0 {
			<-shown // a preview that the panel before made more than once
		}
		c := start(func() (*Setup, error) {
			return Widget(context.Background(), widget.NewMarkdownView("Hello."), &Options{Parent: a.parent, Setup: tc.setup})
		})
		s := a.sheet()
		p := a.pages(shown)
		time.Sleep(time.Second)
		a.do(func() {
			op := currentOp()
			acc := op.Send("printPanel").Send("accessoryControllers").Send("firstObject")
			for _, info := range []darwin.ID{op.Send("printInfo"), acc.Send("representedObject")} {
				if info != 0 && info.SendUint("orientation") != tc.orient {
					t.Errorf("%s: orientation %d, want %d", tc.name, info.SendUint("orientation"), tc.orient)
				}
			}
		})
		if wide := p.size.W > p.size.H; wide != (tc.orient == orientLandscape) {
			t.Errorf("%s: the preview's pages are %v", tc.name, p.size)
		}
		a.picture(s, "preview-start-"+tc.name)
		a.do(func() { key(s, codeEscape, 0) })
		if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
			t.Fatalf("%s: err %v, want ErrCancelled", tc.name, r.err)
		}
	}
}

// A PDF that cannot be printed is an error at once: no panel opens.
func TestPrintPreviewBadPDFE2E(t *testing.T) {
	a := startApp(t)
	c := start(func() (*Setup, error) {
		return PDF(context.Background(), strings.NewReader("no PDF"), &Options{Parent: a.parent})
	})
	if r := a.result(c); r.err == nil || errors.Is(r.err, ErrCancelled) {
		t.Fatalf("err %v, want one about the PDF", r.err)
	}
	a.do(func() {
		if windowNumbered(a.parent).Send("attachedSheet") != 0 {
			t.Error("a panel is open")
		}
	})
}

// A widget that has no room on the first paper still gets its panel,
// without a preview, as another paper may do.
func TestPrintPreviewNoRoomE2E(t *testing.T) {
	a := startApp(t)
	shown := watchPreview(t)
	c := start(func() (*Setup, error) {
		return Widget(context.Background(), widget.NewMarkdownView("Hello."), &Options{Parent: a.parent,
			PDF: &pdfexport.Options{Margin: 5000}})
	})
	s := a.sheet()
	a.do(func() {
		if len(shown) != 0 || currentOp() != 0 {
			t.Error("the panel has a preview")
		}
		key(s, codeEscape, 0)
	})
	if r := a.result(c); !errors.Is(r.err, ErrCancelled) {
		t.Fatalf("err %v, want ErrCancelled", r.err)
	}
}

// Two windows can have a panel at a time: AppKit has one current
// operation, so the second goes without a preview.
func TestPrintPreviewTwoPanelsE2E(t *testing.T) {
	a := startApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := start(func() (*Setup, error) { return PDF(ctx, testPDF(t, 2), &Options{Parent: a.parent}) })
	a.sheet()
	var op darwin.ID
	var other string
	a.do(func() { op, other = currentOp(), ParentOf(a.other) })
	d := start(func() (*Setup, error) {
		return Widget(ctx, widget.NewMarkdownView("Hello."), &Options{Parent: other})
	})
	open := false
	for end := time.Now().Add(20 * time.Second); !open && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		a.do(func() { open = windowNumbered(other).Send("attachedSheet") != 0 })
	}
	if !open {
		t.Error("the second panel did not open")
	}
	time.Sleep(time.Second)
	a.do(func() {
		if op == 0 || currentOp() != op {
			t.Errorf("the current operation is %#x, want the first panel's %#x", currentOp(), op)
		}
	})
	cancel()
	for _, c := range []chan result{c, d} {
		if r := a.result(c); !errors.Is(r.err, context.Canceled) {
			t.Errorf("err %v, want the context's", r.err)
		}
	}
	time.Sleep(700 * time.Millisecond)
	a.do(func() {
		if currentOp() != 0 {
			t.Error("an operation is left behind")
		}
	})
}

// TestPrintPreviewProbeE2E checks nothing: it prints how this macOS
// behaves where its documentation is silent. Set RADUI_PRINT_PROBE=1.
func TestPrintPreviewProbeE2E(t *testing.T) {
	if os.Getenv("RADUI_PRINT_PROBE") == "" {
		t.Skip("set RADUI_PRINT_PROBE=1 to print how the panel behaves")
	}
	a := startApp(t)
	shown := watchPreview(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := &macJob{answer: make(chan uint64, 1), title: "Probe", o: Options{Parent: a.parent,
		Setup: macPrefs{orient: 1, paperW: pdf.A4.Width, paperH: pdf.A4.Height}.setup()}}
	var err error
	if m.libs, err = loadMac(); err != nil {
		t.Fatal(err)
	}
	docs := &layouts{job: widgetJob(widget.NewMarkdownView("# Probe\n\n"+strings.Repeat("Some text.\n\n", 300)), nil)}
	desc := func(info darwin.ID) string {
		return fmt.Sprintf("%#x %v orientation %d %s", info, info.SendSize("paperSize"), info.SendUint("orientation"),
			strings.Join(strings.Fields(info.Send("dictionary").Send("description").GoString()), " "))
	}

	// 1. What does making the operation do to the settings?
	var setup *Setup
	a.do(func() { setup, _, err = m.prepare() })
	if err != nil {
		t.Fatal(err)
	}
	defer m.leave(a.loop)
	data, err := docs.at(setup)
	if err != nil {
		t.Fatal(err)
	}
	if m.preview.doc, _, err = loadPDF(data); err != nil {
		t.Fatal(err)
	}
	a.do(func() {
		m.dropMargins()
		t.Logf("1. settings before: %s", desc(m.info))
		op := m.preview.doc.Send("printOperationForPrintInfo:scalingMode:autoRotate:", m.info, scaleDownToFit, true)
		t.Logf("1. ours after:      %s", desc(m.info))
		t.Logf("1. the operation's: %s", desc(op.Send("printInfo")))
		t.Logf("1. it is current without being set: %v; separate thread %v", currentOp() == op, op.SendBool("canSpawnSeparateThread"))
		notCurrent(op)
		_, err = m.openPanel(true)
	})
	if err != nil {
		t.Fatal(err)
	}
	s := a.sheet()
	a.pages(shown)
	time.Sleep(2 * time.Second)

	// 2. Which NSPrintInfo does the open panel use?
	infos := func(step string) {
		a.do(func() {
			t.Logf("%s: ours %#x %v; the panel's %#x; the accessory's %#x %v; the operation's %#x %v", step,
				m.info, m.info.SendSize("paperSize"), m.panel.Send("printInfo"),
				m.preview.pages.Send("representedObject"), m.panelInfo().SendSize("paperSize"),
				currentOp().Send("printInfo"), currentOp().Send("printInfo").SendSize("paperSize"))
		})
	}
	infos("2. open")

	// 3. What makes the panel draw its preview again?
	last := a.picture(s, "probe-0-open")
	step := func(name string, f func()) {
		t.Helper()
		a.do(f)
		time.Sleep(2 * time.Second)
		now := a.picture(s, "probe-"+name)
		if last != nil && now != nil {
			t.Logf("3. %s: %.2f%% of the panel changed", name, changedPart(last, now)*100)
		}
		last = now
	}
	step("1-nothing", func() {})
	// Without follow nothing tells the panel: is a change of the
	// document alone seen, or one of the settings?
	step("2-page-1-removed", func() { m.preview.doc.Send("removePageAtIndex:", uint64(0)) })
	step("3-told-by-accessory", func() { m.preview.changed() })
	step("4-settings-A5", func() {
		m.panelInfo().Send("setPaperSize:", darwin.Size{W: pdf.A5.Width, H: pdf.A5.Height})
	})
	step("5-told-by-accessory", func() { m.preview.changed() })
	step("6-page-1-removed-again", func() { m.preview.doc.Send("removePageAtIndex:", uint64(0)) })
	step("7-options-set-again", func() {
		o := m.panel.SendUint("options")
		m.panel.Send("setOptions:", o&^panelPreview)
		m.panel.Send("setOptions:", o)
	})

	// 4. Do the panel's own controls change that NSPrintInfo while it is
	// open?
	a.do(func() {
		var walk func(v darwin.ID, depth int)
		walk = func(v darwin.ID, depth int) {
			if depth > 40 {
				return
			}
			if v.SendBool("isKindOfClass:", darwin.Class("NSPopUpButton")) {
				t.Logf("4. pop-up %s: %q", v.Send("className").GoString(), titles(v))
			} else if v.SendBool("isKindOfClass:", darwin.Class("NSControl")) {
				t.Logf("4. %s %q", v.Send("className").GoString(), v.Send("stringValue").GoString())
			}
			subs := v.Send("subviews")
			for i := range subs.SendUint("count") {
				walk(subs.Send("objectAtIndex:", i), depth+1)
			}
		}
		walk(s.Send("contentView"), 0)
	})
	for _, want := range []string{"Letter", "A4"} {
		picked := ""
		a.do(func() { picked = pickPaper(s.Send("contentView"), want, 0) })
		time.Sleep(2 * time.Second)
		infos(fmt.Sprintf("4. picked %q in the panel", picked))
	}
	if d, err := time.ParseDuration(os.Getenv("RADUI_PRINT_HOLD")); err == nil {
		t.Logf("change the paper and the orientation by hand for %v", d)
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(2 * time.Second) {
			infos("4. by hand")
		}
	}
	a.do(func() { endSheets(windowNumbered(a.parent), 0) })
	if _, err := m.wait(ctx, a.loop); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
}

func titles(popup darwin.ID) []string {
	var out []string
	all := popup.Send("itemTitles")
	for i := range min(all.SendUint("count"), 40) {
		out = append(out, all.Send("objectAtIndex:", i).GoString())
	}
	return out
}

// pickPaper chooses the first item that contains want in a pop-up button
// under v, as a click on it does, and returns its title.
func pickPaper(v darwin.ID, want string, depth int) string {
	if depth > 40 {
		return ""
	}
	if v.SendBool("isKindOfClass:", darwin.Class("NSPopUpButton")) {
		for i, title := range titles(v) {
			if strings.Contains(title, want) {
				v.Send("menu").Send("performActionForItemAtIndex:", i)
				return title
			}
		}
	}
	subs := v.Send("subviews")
	for i := range subs.SendUint("count") {
		if t := pickPaper(subs.Send("objectAtIndex:", i), want, depth+1); t != "" {
			return t
		}
	}
	return ""
}
