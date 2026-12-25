//go:build darwin

package print

import (
	"context"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/internal/mainloop"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The page preview in the print panel.
//
// The panel shows the pages of the thread's current NSPrintOperation. For
// the preview that is one made by PDFKit from the document, which never
// runs: the job has an operation of its own, made after the user's
// answer (startJob).
//
// A widget is laid out for the paper, so its preview has to follow the
// panel. AppKit would ask a view of ours for new pages in the middle of
// its own work, with the main thread waiting for Go to lay them out: that
// stops the app, and for good if the content waits for the main thread.
// Instead the caller's goroutine looks at the panel's paper now and then,
// lays the content out, and the pages in the operation's document are
// replaced. The panel is told so in the documented way, by an accessory
// controller that names a property which changes the preview. Until then
// it shows the old pages, scaled to the new paper.

const (
	macPagesClass = "RaduiPrintPages"
	// keyPages is the accessory's property that changes with the pages.
	keyPages = "raduiPages"
)

var macPagesMethods = []darwin.Method{
	{Sel: "localizedSummaryItems", Types: "@@:"},
	{Sel: "keyPathsForValuesAffectingPreview", Types: "@@:"},
	{Sel: keyPages, Types: "@@:"},
}

const (
	// followEvery is how often follow looks at the panel's paper.
	followEvery = 200 * time.Millisecond
	// swapPages is how many pages of a new layout go into the preview in
	// one turn of the app's loop.
	swapPages = 200
)

// macPreview is the panel's preview. All but doc are set only while the
// panel is open.
type macPreview struct {
	doc   darwin.ID   // retained PDFDocument that the panel shows
	op    darwin.ID   // retained NSPrintOperation of doc; 0 without a preview
	pages darwin.ID   // retained accessory controller; 0 if the pages never change
	from  []darwin.ID // retained documents that pages of doc came from
}

// onPreview, when a test sets it, gets the preview's document once the
// panel is to show it, and again after each change of its pages.
var onPreview func(doc darwin.ID)

// startPreview gets the preview ready for the panel to open, and reports
// whether there is one; if not, endPreview is still due. relay says that its pages depend on the paper.
func (m *macJob) startPreview(relay bool) bool {
	p := &m.preview
	ops := darwin.Class("NSPrintOperation")
	// There is one current operation. Another panel's stays.
	if p.doc == 0 || ops.Send("currentOperation") != 0 {
		return false
	}
	if relay {
		if p.pages = newPages(m.title); p.pages == 0 {
			return false
		}
		m.panel.Send("addAccessoryController:", p.pages)
	}
	m.dropMargins()
	// Down to fit, though startJob does not scale pages that fit: the
	// document may not fit the paper chosen later, and the scaling mode
	// cannot be changed.
	op := p.doc.Send("printOperationForPrintInfo:scalingMode:autoRotate:", m.info, scaleDownToFit, true)
	if op == 0 {
		if p.pages != 0 {
			m.panel.Send("removeAccessoryController:", p.pages)
		}
		return false
	}
	p.op = op.Retain()
	op.Send("setJobTitle:", darwin.String(m.title))
	op.Send("setPrintPanel:", m.panel)
	m.setInfo(op) // the panel has to change what the operation reads
	ops.Send("setCurrentOperation:", op)
	if onPreview != nil {
		onPreview(p.doc)
	}
	return true
}

// endPreview takes the preview away, once the panel is closed.
func (m *macJob) endPreview() {
	p := &m.preview
	notCurrent(p.op)
	for _, id := range append([]darwin.ID{p.op, p.pages, p.doc}, p.from...) {
		id.Release() // nothing for 0
	}
	*p = macPreview{}
}

// notCurrent makes sure that op, which is about to go, is not the current
// operation.
func notCurrent(op darwin.ID) {
	ops := darwin.Class("NSPrintOperation")
	if op != 0 && ops.Send("currentOperation") == op {
		ops.Send("setCurrentOperation:", darwin.ID(0))
	}
}

// setAside takes the current operation away until restore is called, if
// it is not own: the preview of another window's panel. AppKit raises an
// exception when an operation is made or run while there is another.
func setAside(own darwin.ID) (restore func()) {
	ops := darwin.Class("NSPrintOperation")
	cur := ops.Send("currentOperation")
	if cur == 0 || cur == own {
		return func() {}
	}
	cur.Retain()
	ops.Send("setCurrentOperation:", darwin.ID(0))
	return func() {
		ops.Send("setCurrentOperation:", cur)
		cur.Release()
	}
}

// pagesClass is the class of the accessory controller. Its answers come
// from the stub and are the same for every panel.
var pagesClass = sync.OnceValues(func() (darwin.ID, error) {
	cls, err := darwin.DefineClass(macPagesClass, "NSViewController", []string{"NSPrintPanelAccessorizing"}, macPagesMethods)
	if err != nil {
		return 0, err
	}
	for sel, answer := range map[string]darwin.ID{
		"localizedSummaryItems":             darwin.Class("NSArray").Send("array"),
		"keyPathsForValuesAffectingPreview": darwin.Class("NSSet").Send("setWithObject:", darwin.String(keyPages)),
		keyPages:                            darwin.Class("NSNumber").Send("numberWithInt:", 0),
	} {
		if err := darwin.SetReply(sel, darwin.Reply{R0: uintptr(answer.Retain())}); err != nil {
			return 0, err
		}
	}
	return cls, nil
})

// newPages makes the accessory controller, retained, or returns 0. The
// panel gives it a section, which has the document's title.
func newPages(title string) darwin.ID {
	cls, err := pagesClass()
	if err != nil {
		return 0
	}
	c := cls.Send("alloc").Send("initWithNibName:bundle:", darwin.ID(0), darwin.ID(0))
	label := darwin.Class("NSTextField").Send("labelWithString:", darwin.String(title))
	label.Send("setLineBreakMode:", uint64(4)) // NSLineBreakByTruncatingTail
	label.Send("sizeToFit")
	size := label.SendRect("frame").Size
	label.Send("setFrameSize:", darwin.Size{W: min(size.W, 260), H: size.H})
	c.Send("setView:", label) // else it looks for a nib
	return c
}

// changed tells the panel that the preview has new pages.
func (p *macPreview) changed() {
	key := darwin.String(keyPages)
	p.pages.Send("willChangeValueForKey:", key)
	old := p.pages.Send(keyPages)
	next := darwin.Class("NSNumber").Send("alloc").Send("initWithInt:", int32(old.SendUint("intValue"))+1)
	if darwin.SetReply(keyPages, darwin.Reply{R0: uintptr(next)}) == nil {
		old.Send("autorelease")
	}
	p.pages.Send("didChangeValueForKey:", key)
}

// follow is wait while the panel is open with a preview of the document
// for shown: when the user takes another paper it lays the document out
// again. It does so on this goroutine, one paper after another, so the
// panel's answer and the end of ctx wait for a layout to end, as they do
// for the job's.
func (m *macJob) follow(ctx context.Context, loop *mainloop.Loop, docs *layouts, shown pdf.Size) (uint64, error) {
	tick := time.NewTicker(followEvery)
	defer tick.Stop()
	for {
		v, ticked, err := m.waitTick(ctx, loop, tick.C)
		if !ticked {
			return v, err
		}
		var setup *Setup
		if err := loop.Do(ctx, func() {
			if m.preview.op != 0 {
				setup = m.prefs(m.panelInfo()).setup()
			}
		}); err != nil {
			return 0, loopErr(err)
		}
		if setup == nil || docs.paper(setup) == shown {
			continue // no preview, answered meanwhile, or the same paper
		}
		shown = docs.paper(setup)
		data, err := docs.at(setup)
		if err != nil {
			continue // the job says so, if the user stays with this paper
		}
		doc, _, err := loadPDF(data)
		if err != nil {
			continue
		}
		if err := m.showPages(ctx, loop, doc); err != nil {
			return 0, loopErr(err)
		}
	}
}

// panelInfo is the NSPrintInfo that the open panel changes. AppKit gives
// it to the accessory; it should be the one the panel was opened with.
func (m *macJob) panelInfo() darwin.ID {
	info := m.preview.pages.Send("representedObject")
	if info != 0 && info.SendBool("isKindOfClass:", darwin.Class("NSPrintInfo")) {
		return info
	}
	return m.info
}

// showPages puts the pages of next, which it takes over, in the place of
// the preview's. The operation keeps its document, so the pages move over
// to that, some in every turn of the loop: a long document has thousands.
func (m *macJob) showPages(ctx context.Context, loop *mainloop.Loop, next darwin.ID) error {
	p := &m.preview
	taken := false
	var old, added, n uint64
	for done := false; !done; {
		err := loop.Do(ctx, func() {
			if p.op == 0 { // the panel is closed
				done = true
				return
			}
			if !taken {
				taken = true
				p.from = append(p.from, next)
				old, n = p.doc.SendUint("pageCount"), next.SendUint("pageCount")
			}
			for range swapPages {
				switch {
				case added < n:
					p.doc.Send("insertPage:atIndex:", next.Send("pageAtIndex:", added), old+added)
					added++
				case old > 0:
					p.doc.Send("removePageAtIndex:", uint64(0))
					old--
				default:
					done = true
				}
			}
			if !done {
				return
			}
			// No page is left of the documents before.
			for _, d := range p.from[:len(p.from)-1] {
				d.Release()
			}
			p.from = []darwin.ID{next}
			p.changed()
			if onPreview != nil {
				onPreview(p.doc)
			}
		})
		if err != nil || done {
			if !taken {
				next.Release()
			}
			return err
		}
	}
	return nil
}
