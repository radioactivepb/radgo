package setup

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/internal/threadexit"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// taskDialog is the setup program's window: one Windows task dialog
// that moves from page to page. The dialog has a thread of its own and
// the program's flow runs beside it.
type taskDialog struct {
	h      uintptr // the window, once made
	opened bool
	failed bool
	pages  []*rawPage              // what Windows may still read
	next   atomic.Pointer[rawPage] // the page being shown
	// shown is the page on screen, which the callback sets. Clicks carry
	// it, so that a second click on a page's button does not count
	// for the next page.
	shown   atomic.Pointer[rawPage]
	checked atomic.Bool
	closing atomic.Bool
	clicks  chan click
	moved   chan struct{} // a page is there
	ready   chan struct{} // closed when the dialog is made or has failed
	done    chan struct{} // closed when it is gone
}

type click struct {
	page *rawPage
	b    button
}

// The one dialog of the process, for its callback: a callback made with
// syscall.NewCallback is never freed, so it is made once.
var (
	theDialog  *taskDialog
	dialogProc = sync.OnceValue(func() uintptr { return syscall.NewCallback(dialogCallback) })
)

var procTaskDialogIndirect = win32.NewDLL("comctl32.dll").Proc("TaskDialogIndirect")

const (
	tdfAllowCancel   = 0x0008
	tdfMarquee       = 0x0400
	tdfCanMinimize   = 0x8000
	tdfSizeToContent = 0x01000000

	tdnCreated       = 0
	tdnNavigated     = 1
	tdnButtonClicked = 2
	tdnVerification  = 8

	tdmNavigatePage      = 0x400 + 101
	tdmClickButton       = 0x400 + 102
	tdmSetMarquee        = 0x400 + 107
	tdmEnableButton      = 0x400 + 111
	tdmClickVerification = 0x400 + 113

	idCancel = 2
	idYes    = 100
)

func (d *taskDialog) ask(p page) (button, bool) {
	raw := d.show(p)
	if d.failed {
		return buttonNone, false
	}
	for {
		select {
		case c := <-d.clicks:
			if c.page == raw {
				return c.b, d.checked.Load()
			}
		case <-d.done:
			return buttonNone, false
		}
	}
}

func (d *taskDialog) busy(p page) { d.show(p) }

// show puts p on screen.
func (d *taskDialog) show(p page) *rawPage {
	raw := newRawPage(p)
	d.pages = append(d.pages, raw)
	d.next.Store(raw)
	d.checked.Store(false)
	if !d.opened {
		d.opened = true
		d.clicks, d.moved = make(chan click, 16), make(chan struct{}, 16)
		d.ready, d.done = make(chan struct{}), make(chan struct{})
		theDialog = d
		go d.loop(raw)
		<-d.ready
		return raw
	}
	if d.failed {
		d.plainBox(raw)
		return raw
	}
	// Windows says that the page is there (TDN_NAVIGATED) some time after
	// SendMessage returns. When it cannot show the page, it closes the
	// dialog.
	win32.SendMessage(win32.HWND(d.h), tdmNavigatePage, 0, raw.config())
	timeout := time.After(10 * time.Second)
	for d.shown.Load() != raw {
		select {
		case <-d.moved:
			continue
		case <-d.done:
		case <-timeout:
		}
		d.failed = true
		d.plainBox(raw)
		break
	}
	return raw
}

// plainBox shows a page that asks nothing without the dialog.
func (d *taskDialog) plainBox(raw *rawPage) {
	if raw.plain != "" {
		win32.MessageBox(0, raw.plain, "Setup", raw.plainIcon)
	}
}

func (d *taskDialog) loop(raw *rawPage) {
	runtime.LockOSThread() // the thread ends with the dialog, where it may
	defer threadexit.Unlock()
	defer close(d.done)
	// Windows greys the check box out when nothing takes its last state,
	// although the callback hears of every change.
	box := new(int32)
	hr, _, _ := procTaskDialogIndirect.Call(raw.config(), 0, 0, uintptr(unsafe.Pointer(box)))
	if d.h == 0 { // never made
		d.failed = true
		text := raw.plain
		if text == "" {
			text = fmt.Sprintf("The setup window cannot be shown (%#x). Start this program with --silent to go on without it.", uint32(hr))
		}
		win32.MessageBox(0, text, "Setup", 0x10) // MB_ICONERROR
		close(d.ready)
	}
}

func (d *taskDialog) close() {
	if !d.opened || d.h == 0 {
		return
	}
	d.closing.Store(true)
	win32.PostMessage(win32.HWND(d.h), tdmEnableButton, idCancel, 1)
	win32.PostMessage(win32.HWND(d.h), tdmClickButton, idCancel, 0)
	select {
	case <-d.done:
	case <-time.After(5 * time.Second): // the process ends all the same
	}
}

func dialogCallback(h, msg, wp, lp, _ uintptr) uintptr {
	d := theDialog
	switch msg {
	case tdnCreated, tdnNavigated:
		raw := d.next.Load()
		d.shown.Store(raw)
		if raw.busy {
			win32.SendMessage(win32.HWND(h), tdmSetMarquee, 1, 0)
			win32.SendMessage(win32.HWND(h), tdmEnableButton, idCancel, 0)
		}
		// The state is what the box says: its notification sets it.
		d.checked.Store(false)
		if raw.checked {
			win32.SendMessage(win32.HWND(h), tdmClickVerification, 1, 0)
		}
		if msg == tdnCreated {
			d.h = h
			close(d.ready)
		}
		select {
		case d.moved <- struct{}{}:
		default: // nobody waits; shown says it
		}
	case tdnVerification:
		d.checked.Store(wp != 0)
	case tdnButtonClicked:
		if d.closing.Load() {
			return 0 // S_OK: the dialog closes
		}
		raw := d.shown.Load()
		if raw.busy {
			return 1
		}
		b := buttonCancel
		if wp == idYes {
			b = buttonYes
		}
		select {
		case d.clicks <- click{raw, b}:
		default: // the flow is behind by 16 clicks
		}
		return 1 // S_FALSE: it stays, for the next page
	}
	return 0
}

// rawPage is a TASKDIALOGCONFIG and all it points to. Windows' headers
// pack the structure to 1 byte, which no Go struct can express, so it is
// written field by field. keep holds the memory it points to.
type rawPage struct {
	cfg  []byte
	keep []any
	busy bool
	// checked says to tick the box once the page is there. Not with
	// TDF_VERIFICATION_FLAG_CHECKED: a box that starts ticked that way
	// is announced as not ticked by UI Automation until its first change.
	checked bool
	plain   string // for a message box when there is no task dialog; "" if p asks something
	// plainIcon is the icon of that box.
	plainIcon uint32
}

func (r *rawPage) config() uintptr { return uintptr(unsafe.Pointer(&r.cfg[0])) }

func (r *rawPage) u32(b *[]byte, v uint32) { *b = binary.LittleEndian.AppendUint32(*b, v) }

func (r *rawPage) ptr(b *[]byte, v uintptr) {
	if unsafe.Sizeof(v) == 8 {
		*b = binary.LittleEndian.AppendUint64(*b, uint64(v))
	} else {
		*b = binary.LittleEndian.AppendUint32(*b, uint32(v))
	}
}

// str returns the address of s in UTF-16, or 0 for "". Windows ends a
// text at a NUL.
func (r *rawPage) str(s string) uintptr {
	if s == "" {
		return 0
	}
	p := win32.UTF16Ptr(strings.ReplaceAll(s, "\x00", " "))
	r.keep = append(r.keep, p)
	return uintptr(unsafe.Pointer(p))
}

// label is str for a button or box, where "&" marks a shortcut key.
func (r *rawPage) label(s string) uintptr { return r.str(strings.ReplaceAll(s, "&", "&&")) }

func newRawPage(p page) *rawPage {
	r := &rawPage{busy: p.busy, checked: p.checked && p.check != ""}
	if !p.busy && (p.yes == "" || p.cancel == "") { // with only "Close" to say no, it tells
		r.plain = strings.TrimSpace(strings.TrimSpace(p.heading+"\n\n"+p.text) + "\n\n" + p.details)
		r.plainIcon = 0x40 // MB_ICONINFORMATION
		if p.icon == iconError {
			r.plainIcon = 0x10 // MB_ICONERROR
		}
	}
	flags := uint32(tdfAllowCancel | tdfCanMinimize | tdfSizeToContent)
	if p.busy {
		flags = tdfMarquee | tdfCanMinimize | tdfSizeToContent
	}
	var inst, ico uintptr
	switch p.icon {
	case iconApp:
		// The setup program's own icon, resource 1, if it has one.
		if _, err := win32.LoadIcon(win32.GetModuleHandle(), 1); err == nil {
			inst, ico = uintptr(win32.GetModuleHandle()), 1
		}
	case iconWarning:
		ico = 0xFFFF // TD_WARNING_ICON
	case iconError:
		ico = 0xFFFE // TD_ERROR_ICON
	}
	cancel := p.cancel
	if cancel == "" {
		cancel = "Close"
	}
	var buttons []byte
	n, def := uint32(1), uint32(idCancel)
	if p.yes != "" {
		r.u32(&buttons, idYes)
		r.ptr(&buttons, r.label(p.yes))
		n = 2
		if p.icon == iconApp {
			def = idYes
		}
	}
	r.u32(&buttons, idCancel)
	r.ptr(&buttons, r.label(cancel))
	r.keep = append(r.keep, buttons)

	var b []byte
	r.u32(&b, 0) // cbSize, below
	r.ptr(&b, 0) // hwndParent
	r.ptr(&b, inst)
	r.u32(&b, flags)
	r.u32(&b, 0) // dwCommonButtons
	r.ptr(&b, r.str(p.title))
	r.ptr(&b, ico)
	r.ptr(&b, r.str(p.heading))
	r.ptr(&b, r.str(p.text))
	r.u32(&b, n)
	r.ptr(&b, uintptr(unsafe.Pointer(&buttons[0])))
	r.u32(&b, def)
	r.u32(&b, 0) // cRadioButtons
	r.ptr(&b, 0) // pRadioButtons
	r.u32(&b, 0) // nDefaultRadioButton
	r.ptr(&b, r.label(p.check))
	r.ptr(&b, r.str(p.details))
	r.ptr(&b, 0) // pszExpandedControlText: Windows' own words
	r.ptr(&b, 0) // pszCollapsedControlText
	r.ptr(&b, 0) // hFooterIcon
	r.ptr(&b, 0) // pszFooter
	r.ptr(&b, dialogProc())
	r.ptr(&b, 0) // lpCallbackData
	r.u32(&b, 0) // cxWidth
	binary.LittleEndian.PutUint32(b, uint32(len(b)))
	r.cfg = b
	return r
}
