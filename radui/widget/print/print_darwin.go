//go:build darwin

package print

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/internal/mainloop"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Printing on macOS: AppKit's print panel, then a PDFKit print
// operation for the document.
//
// AppKit is only used on the main thread, which package window's loop
// owns: everything below that takes no context runs there, through
// mainloop. The panel and the operation are sheets on the parent window,
// so the app goes on meanwhile. AppKit tells their end to a delegate
// whose methods are radlib's stub (darwin.DefineClass): the call is
// recorded and handed to macJob.ended from package window's loop, with
// no call from C into Go.

const (
	macDelegateClass = "RaduiPrintDelegate"
	selPanelEnded    = "raduiPrintPanelDidEnd:returnCode:contextInfo:"
	selJobEnded      = "raduiPrintOperationDidRun:success:contextInfo:"
)

var macDelegateMethods = []darwin.Method{
	{Sel: selPanelEnded, Types: "v@:@q^v"}, // void (NSPrintPanel *, NSInteger, void *)
	{Sel: selJobEnded, Types: "v@:@B^v"},   // void (NSPrintOperation *, BOOL, void *)
}

// Values of AppKit's and PrintCore's enums.
const (
	modalOK = 1 // NSModalResponseOK

	panelCopies      = 1 << 0 // NSPrintPanelShows...
	panelPageRange   = 1 << 1
	panelPaperSize   = 1 << 2
	panelOrientation = 1 << 3

	orientPortrait  = 0 // NSPaperOrientation
	orientLandscape = 1

	scaleNone      = 0 // PDFPrintScalingMode
	scaleDownToFit = 2

	cropBox = 1 // PDFDisplayBox
)

// beforeRun, when a test sets it, gets the job's NSPrintInfo just before
// the job runs, to send it to a file. An error stops the job.
var beforeRun func(info darwin.ID) error

// checkRun, when a test sets it, gets the operation about to run and
// whether it runs as a sheet. An error stops it.
var checkRun func(op darwin.ID, sheet bool) error

// macParent is Options.Parent for a window number.
func macParent(number int64) string { return "macos:" + strconv.FormatInt(number, 10) }

// parentOfView is ParentOf for a window's content view.
func parentOfView(view uintptr) string {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	n := int64(darwin.ID(view).Send("window").SendUint("windowNumber"))
	if n <= 0 { // no window on the screen
		return ""
	}
	return macParent(n)
}

// windowNumbered is the app's window that parent names, or 0 when it
// does not name one, or one that is closed by now. A window number,
// unlike a pointer, can be looked up after its window has gone.
func windowNumbered(parent string) darwin.ID {
	s, ok := strings.CutPrefix(parent, "macos:")
	n, err := strconv.ParseInt(s, 10, 64)
	if !ok || err != nil || n <= 0 {
		return 0
	}
	return nsApp().Send("windowWithWindowNumber:", n)
}

func nsApp() darwin.ID { return darwin.Class("NSApplication").Send("sharedApplication") }

// macLibs are the parts of the frameworks only printing needs.
type macLibs struct {
	getDuplex, setDuplex uintptr // PMGetDuplex, PMSetDuplex; 0 if missing
	setJobName           uintptr // PMPrintSettingsSetJobName; 0 if missing
}

var loadMac = sync.OnceValues(func() (*macLibs, error) {
	const mode = ffi.RTLD_NOW | ffi.RTLD_GLOBAL
	if _, err := ffi.Open("/System/Library/Frameworks/PDFKit.framework/PDFKit", mode); err != nil {
		return nil, err
	}
	if darwin.Class("PDFDocument") == 0 {
		return nil, errors.New("no PDFKit")
	}
	l := &macLibs{}
	if as, err := ffi.Open("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices", mode); err == nil {
		l.getDuplex, _ = as.Sym("PMGetDuplex")
		l.setDuplex, _ = as.Sym("PMSetDuplex")
		l.setJobName, _ = as.Sym("PMPrintSettingsSetJobName")
	}
	return l, nil
})

// macJob is one call of Widget or PDF. Only the main thread uses it,
// answer apart. It lives until AppKit's last call for it, so a caller
// whose context ends need not wait for that.
type macJob struct {
	o        Options
	title    string
	libs     *macLibs
	info     darwin.ID // retained NSPrintInfo
	delegate darwin.ID // retained
	unhandle func()
	panel    darwin.ID // retained NSPrintPanel
	doc      darwin.ID // retained PDFDocument
	op       darwin.ID // retained NSPrintOperation that runOp is to run
	unhold   func()    // undoes mainloop's Hold for the running operation
	// open is set while a sheet is on the window and AppKit owes the
	// delegate a call.
	open bool
	// gone is set when the caller has given up while open: that call
	// then releases the job.
	gone bool
	// answer gets AppKit's answer to the panel or the operation. It
	// holds one, so the main thread never waits for the caller.
	answer chan uint64
}

// run shows the print panel, has j.write make the document once the
// user has chosen, and prints it with the panel's settings.
func run(ctx context.Context, opt *Options, j job) (*Setup, error) {
	m := &macJob{answer: make(chan uint64, 1)}
	if opt != nil {
		m.o = *opt
	}
	m.title = jobTitle(&m.o, m.o.Strings.filled())
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	loop := mainloop.Current()
	if loop == nil {
		return nil, fmt.Errorf("%w: no window.App is open", ErrUnavailable)
	}
	if err := darwin.Load(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if darwin.Class("NSThread").SendBool("isMainThread") {
		return nil, errors.New("print: called on the UI goroutine, which has to show the dialog")
	}
	var err error
	if m.libs, err = loadMac(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}

	var sheet bool
	if derr := loop.Do(ctx, func() { sheet, err = m.openPanel() }); derr != nil {
		return nil, loopErr(derr)
	}
	if err != nil {
		return nil, err // nothing to release: openPanel has done it
	}
	defer m.leave(loop)
	setup, err := m.choose(ctx, loop, sheet)
	if err != nil {
		return nil, err
	}
	// The document is made here, not on the main thread.
	var doc bytes.Buffer
	if err := j.write(setup, &doc); err != nil {
		return nil, fmt.Errorf("print: %w", err)
	}
	size, err := m.load(doc.Bytes())
	if err != nil {
		return nil, err
	}
	if err := m.sheetGone(ctx, loop); err != nil {
		return nil, err
	}
	if derr := loop.Do(ctx, func() { sheet, err = m.startJob(size) }); derr != nil {
		return nil, loopErr(derr)
	}
	if err != nil {
		return nil, err
	}
	if !sheet {
		if err := loop.DoModal(ctx, m.runOp); err != nil {
			return nil, loopErr(err)
		}
	}
	ok, err := m.wait(ctx, loop)
	if err != nil {
		return nil, err
	}
	if ok != 0 {
		return setup, nil
	}
	cancelled := false
	if err := loop.Do(ctx, func() { cancelled = m.cancelled() }); err != nil {
		return nil, loopErr(err)
	}
	if cancelled {
		return nil, ErrCancelled
	}
	return nil, errors.New("print: macOS could not print the document")
}

// choose waits for the user's answer to the panel and returns the
// choices. sheet is whether the panel is open as one.
func (m *macJob) choose(ctx context.Context, loop *mainloop.Loop, sheet bool) (*Setup, error) {
	if !sheet {
		if err := loop.DoModal(ctx, func() { m.runPanel(ctx) }); err != nil {
			return nil, loopErr(err)
		}
	}
	code, err := m.wait(ctx, loop)
	if err != nil {
		return nil, err
	}
	if code != modalOK {
		return nil, ErrCancelled
	}
	var setup *Setup
	if err := loop.Do(ctx, func() { setup = m.prefs().setup() }); err != nil {
		return nil, loopErr(err)
	}
	return setup, nil
}

// loopErr is the error for a function that loop did not run: ctx's, or
// ErrCancelled when the app has closed, as when its window does.
func loopErr(err error) error {
	if errors.Is(err, mainloop.ErrClosed) {
		return ErrCancelled
	}
	return err
}

// wait waits for the answer to the panel or the operation. ctx's error
// wins over an answer that raced with it, as Widget's doc promises.
func (m *macJob) wait(ctx context.Context, loop *mainloop.Loop) (uint64, error) {
	select {
	case v := <-m.answer:
		return v, ctx.Err()
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-loop.Done():
		// The app may have waited for the job before it closed.
		select {
		case v := <-m.answer:
			return v, ctx.Err()
		default:
			return 0, ErrCancelled
		}
	}
}

// sheetGone waits until the parent window has no sheet: the print panel
// is still sliding out when it has been answered, and the job's sheet
// could not open. It gives up on one that stays.
func (m *macJob) sheetGone(ctx context.Context, loop *mainloop.Loop) error {
	for range 100 {
		gone := false
		if err := loop.Do(ctx, func() { gone = windowNumbered(m.o.Parent).Send("attachedSheet") == 0 }); err != nil {
			return loopErr(err)
		}
		if gone {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

// leave gives the job up once run returns. It does not wait for the main
// thread. When the app has closed the few objects stay behind.
func (m *macJob) leave(loop *mainloop.Loop) {
	go loop.Do(context.Background(), func() {
		if !m.open {
			m.release()
			return
		}
		m.gone = true
		if m.panel != 0 {
			endSheets(windowNumbered(m.o.Parent), 0)
		}
		// An operation goes on: it has its document.
	})
}

// endSheets cancels the sheets on win, the innermost first: the print
// panel's Save as PDF opens one on the panel.
func endSheets(win darwin.ID, depth int) {
	s := win.Send("attachedSheet")
	if s == 0 || depth > 8 { // more than AppKit ever nests
		return
	}
	endSheets(s, depth+1)
	win.Send("endSheet:returnCode:", s, 0) // NSModalResponseCancel
}

// openPanel makes the job's objects and opens the panel as a sheet on
// the parent window, and reports whether it did. Without a window it
// leaves that to runPanel.
func (m *macJob) openPanel() (sheet bool, err error) {
	cls, err := darwin.DefineClass(macDelegateClass, "NSObject", nil, macDelegateMethods)
	if err != nil {
		return false, fmt.Errorf("print: %w", err)
	}
	for _, d := range macDelegateMethods {
		if err := darwin.SetReply(d.Sel, darwin.Reply{Record: true}); err != nil {
			return false, fmt.Errorf("print: %w", err)
		}
	}
	m.delegate = cls.Send("alloc").Send("init")
	m.unhandle = darwin.HandleRecorded(m.ended)
	m.info = darwin.Class("NSPrintInfo").Send("sharedPrintInfo").Send("copy")
	m.setPrefs(macPrefsFromSetup(m.o.Setup))
	m.panel = darwin.Class("NSPrintPanel").Send("printPanel").Retain()
	if m.info == 0 || m.panel == 0 {
		m.release()
		return false, fmt.Errorf("%w: AppKit gave no print panel", ErrUnavailable)
	}
	m.panel.Send("setOptions:", uint64(panelCopies|panelPageRange|panelPaperSize|panelOrientation))
	if t := m.o.Strings.Print; t != "" { // else AppKit's own, translated
		m.panel.Send("setDefaultButtonTitle:", darwin.String(strings.Replace(t, "_", "", 1)))
	}
	const begin = "beginSheetWithPrintInfo:modalForWindow:delegate:didEndSelector:contextInfo:"
	win := windowNumbered(m.o.Parent)
	// A window that has a sheet already would keep this one waiting
	// behind it.
	if win == 0 || !win.SendBool("isVisible") || win.Send("attachedSheet") != 0 ||
		!m.panel.SendBool("respondsToSelector:", darwin.Sel(begin)) {
		return false, nil
	}
	m.open = true
	m.panel.Send(begin, m.info, win, m.delegate, darwin.Sel(selPanelEnded), uintptr(0))
	return true, nil
}

// runPanel shows the panel on its own and returns when it is answered.
// The app stands still meanwhile, as in a file dialog.
func (m *macJob) runPanel(ctx context.Context) {
	stop := abortModalWhen(ctx)
	defer stop()
	m.answer <- m.panel.SendUint("runModalWithPrintInfo:", m.info)
}

// abortModalWhen ends the main thread's modal loop once ctx has ended,
// until stop is called, on the main thread.
func abortModalWhen(ctx context.Context) (stop func()) {
	// abortModal has to be called inside the modal loop. A message sent
	// to the main thread too late would wait for the app's next modal
	// loop and end that, so it goes through an NSInvocation, which stop
	// takes the target from.
	app, sel := nsApp(), darwin.Sel("abortModal")
	inv := darwin.Class("NSInvocation").Send("invocationWithMethodSignature:",
		app.Send("methodSignatureForSelector:", sel)).Retain()
	inv.Send("setSelector:", sel)
	inv.Send("setTarget:", app)
	modes := darwin.Class("NSArray").Send("arrayWithObject:", darwin.Global("NSModalPanelRunLoopMode")).Retain()
	quit, left := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(left)
		select {
		case <-ctx.Done():
		case <-quit:
			return
		}
		// Once for each modal loop, should the panel have opened one.
		for {
			pool := darwin.PoolPush()
			inv.Send("performSelectorOnMainThread:withObject:waitUntilDone:modes:",
				darwin.Sel("invoke"), darwin.ID(0), false, modes)
			darwin.PoolPop(pool)
			select {
			case <-quit:
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
	}()
	return func() {
		close(quit)
		<-left // it never waits for this thread
		inv.Send("setTarget:", darwin.ID(0))
		inv.Release() // a message still on its way holds its own
		modes.Release()
	}
}

// ended takes AppKit's call that the open panel or operation is over.
func (m *macJob) ended(c darwin.Call) bool {
	if m.delegate == 0 || c.Self != m.delegate {
		return false
	}
	v := uint64(c.Ints[3]) // after self, _cmd and the panel or operation
	if c.Sel == darwin.Sel(selJobEnded) {
		v &= 0xff // a BOOL
	}
	m.open = false
	if m.unhold != nil {
		m.unhold()
		m.unhold = nil
	}
	if m.gone {
		m.release()
		return true
	}
	m.answer <- v
	return true
}

// release gives the job's objects back.
func (m *macJob) release() {
	if m.unhandle != nil {
		m.unhandle()
		m.unhandle = nil
	}
	for _, id := range []*darwin.ID{&m.panel, &m.op, &m.doc, &m.info, &m.delegate} {
		id.Release() // nothing for 0
		*id = 0
	}
}

// load makes the PDFDocument from doc and returns the size of paper that
// takes all its pages, upright. The caller's goroutine does this, as it
// takes long for a long document; the main thread has no use for m.doc
// until startJob.
func (m *macJob) load(doc []byte) (darwin.Size, error) {
	var most darwin.Size
	if len(doc) == 0 {
		return most, errors.New("print: the document is empty")
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	data := darwin.Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&doc[0]), len(doc))
	m.doc = darwin.Class("PDFDocument").Send("alloc").Send("initWithData:", data)
	switch {
	case m.doc == 0:
		return most, errors.New("print: macOS cannot read the PDF")
	case m.doc.SendBool("isLocked"):
		return most, errors.New("print: the PDF needs a password")
	case !m.doc.SendBool("allowsPrinting"):
		return most, errors.New("print: the PDF does not allow printing")
	}
	n := m.doc.SendUint("pageCount")
	if n == 0 {
		return most, errors.New("print: the PDF has no pages")
	}
	for i := range n {
		pool := darwin.PoolPush()
		r := m.doc.Send("pageAtIndex:", i).SendRect("boundsForBox:", cropBox)
		darwin.PoolPop(pool)
		most.W = max(most.W, min(r.Size.W, r.Size.H))
		most.H = max(most.H, max(r.Size.W, r.Size.H))
	}
	return most, nil
}

// startJob prints the document, whose pages take paper of size, with the
// panel's settings. It reports whether that goes on in a sheet, with
// ended to follow; else runOp has to run it.
func (m *macJob) startJob(size darwin.Size) (sheet bool, err error) {
	m.panel.Release()
	m.panel = 0
	// The pages bring their own margins.
	for _, s := range []string{"setLeftMargin:", "setRightMargin:", "setTopMargin:", "setBottomMargin:"} {
		m.info.Send(s, 0.0)
	}
	m.info.Send("setHorizontallyCentered:", true)
	m.info.Send("setVerticallyCentered:", true)
	if beforeRun != nil {
		if err := beforeRun(m.info); err != nil {
			return false, err
		}
	}
	scale := scaleNone
	if !fits(size, m.info.SendSize("paperSize")) {
		scale = scaleDownToFit
	}
	op := m.doc.Send("printOperationForPrintInfo:scalingMode:autoRotate:", m.info, scale, true)
	if op == 0 {
		return false, errors.New("print: macOS cannot print the PDF")
	}
	op.Send("setJobTitle:", darwin.String(m.title))
	op.Send("setShowsPrintPanel:", false)
	m.setInfo(op)
	// A minimized or hidden window cannot show a sheet.
	win := windowNumbered(m.o.Parent)
	sheet = win != 0 && win.SendBool("isVisible") && win.Send("attachedSheet") == 0
	if checkRun != nil {
		if err := checkRun(op, sheet); err != nil {
			return false, err
		}
	}
	if !sheet {
		m.op = op.Retain()
		return false, nil
	}
	op.Send("setCanSpawnSeparateThread:", true) // the app goes on
	m.open = true
	if loop := mainloop.Current(); loop != nil {
		m.unhold = loop.Hold(uintptr(win))
	}
	op.Send("runOperationModalForWindow:delegate:didRunSelector:contextInfo:",
		win, m.delegate, darwin.Sel(selJobEnded), uintptr(0))
	return true, nil
}

// runOp runs the operation on its own and returns when it is done. The
// app stands still meanwhile.
func (m *macJob) runOp() {
	var ok uint64
	if m.op.SendBool("runOperation") {
		ok = 1
	}
	m.answer <- ok
}

// setInfo keeps the operation's own NSPrintInfo, a copy of ours, where
// AppKit notes that the user cancelled.
func (m *macJob) setInfo(op darwin.ID) {
	if info := op.Send("printInfo"); info != 0 && info != m.info {
		info.Retain()
		m.info.Release()
		m.info = info
	}
}

// cancelled reports whether the user cancelled the job in its progress
// panel.
func (m *macJob) cancelled() bool {
	return m.info.Send("jobDisposition").GoString() == darwin.Global("NSPrintCancelJob").GoString()
}

// fits reports whether pages of at most size fit on the paper, upright
// or turned. size is upright.
func fits(size, paper darwin.Size) bool {
	const slack = 1 // point: page sizes are rounded
	return size.W <= min(paper.W, paper.H)+slack && size.H <= max(paper.W, paper.H)+slack
}

// setPrefs puts p into the job's NSPrintInfo. What p does not know stays
// as the system has it.
func (m *macJob) setPrefs(p macPrefs) {
	info := m.info
	if p.printer != "" {
		if pr := darwin.Class("NSPrinter").Send("printerWithName:", darwin.String(p.printer)); pr != 0 {
			info.Send("setPrinter:", pr)
		}
	}
	if p.paperW > 0 && p.paperH > 0 {
		info.Send("setOrientation:", orientPortrait)
		info.Send("setPaperSize:", darwin.Size{W: p.paperW, H: p.paperH})
	}
	switch p.orient {
	case 1:
		info.Send("setOrientation:", orientPortrait)
	case 2:
		info.Send("setOrientation:", orientLandscape)
	}
	d := info.Send("dictionary")
	num := func(key string, v int) {
		if k := darwin.Global(key); k != 0 {
			d.Send("setObject:forKey:", darwin.Class("NSNumber").Send("numberWithInt:", v), k)
		}
	}
	if p.copies > 0 {
		num("NSPrintCopies", p.copies)
	}
	if p.collate != 0 {
		num("NSPrintMustCollate", 2-p.collate)
	}
	if p.first > 0 {
		num("NSPrintAllPages", 0)
		num("NSPrintFirstPage", p.first)
		num("NSPrintLastPage", p.last)
	}
	settings := info.Send("PMPrintSettings")
	if settings == 0 {
		return
	}
	if p.duplex != 0 && m.libs.setDuplex != 0 {
		ffi.Call(m.libs.setDuplex, uintptr(settings), uintptr(p.duplex))
	}
	if m.libs.setJobName != 0 { // the name Save as PDF suggests
		ffi.Call(m.libs.setJobName, uintptr(settings), uintptr(darwin.String(m.title)))
	}
	info.Send("updateFromPMPrintSettings")
}

// prefs reads the user's choices from the job's NSPrintInfo.
func (m *macJob) prefs() macPrefs {
	info := m.info
	d := info.Send("dictionary")
	num := func(key string) darwin.ID {
		if k := darwin.Global(key); k != 0 {
			return d.Send("objectForKey:", k)
		}
		return 0
	}
	p := macPrefs{
		printer: info.Send("printer").Send("name").GoString(),
		copies:  int(int32(num("NSPrintCopies").SendUint("intValue"))),
		paper:   info.Send("paperName").GoString(),
		orient:  1,
	}
	if n := num("NSPrintMustCollate"); n != 0 {
		p.collate = 2
		if n.SendBool("boolValue") {
			p.collate = 1
		}
	}
	if info.SendUint("orientation") == orientLandscape {
		p.orient = 2
	}
	size := info.SendSize("paperSize")
	p.paperW, p.paperH = min(size.W, size.H), max(size.W, size.H)
	if all := num("NSPrintAllPages"); all != 0 && !all.SendBool("boolValue") {
		p.first = int(int32(num("NSPrintFirstPage").SendUint("intValue")))
		p.last = int(int32(num("NSPrintLastPage").SendUint("intValue")))
	}
	if settings := info.Send("PMPrintSettings"); settings != 0 && m.libs.getDuplex != 0 {
		var mode uint32
		f := new(ffi.Frame).Int(uintptr(settings)).Ptr(unsafe.Pointer(&mode))
		if f.Call(m.libs.getDuplex) == nil && int32(f.R0) == 0 {
			p.duplex = int(mode)
		}
	}
	return p
}
