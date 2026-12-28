//go:build windows

package window

import (
	"errors"
	"fmt"
	"image"
	"math"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// The Windows backend: one process-wide window class whose window
// procedure (a syscall.NewCallback, which can't be freed) dispatches to
// the window registered for each HWND.
//
// Threads: each App's windows live on a UI thread of their own (see
// uiThread), not on the app's goroutine. Windows delivers a window's
// messages on the thread that created it, and every Win32 call the
// backend makes runs there: the App's methods reach it through winApp
// and winWin, which hand each call to the UI thread and wait for it, so
// the app's goroutine and the UI thread never run at the same time.
// This is what lets the app draw during a live resize or move: Windows
// then runs its own modal loop inside DispatchMessage, on the UI thread.
// WM_ENTERSIZEMOVE starts a timer; on each WM_TIMER and WM_SIZE in that
// loop, when the app is waiting in Poll and has events or a frame due,
// the UI thread answers the wait (modalTick) and serves the app's calls
// (Framebuffer, Present) from inside the window procedure until the app
// polls again, then returns to the modal loop. WM_EXITSIZEMOVE stops
// the timer. WM_PAINT shows the last frame and fills any part of the
// window it doesn't cover with the colour of the frame's corner.
//
// Frames are drawn into a top-down 32-bit DIB section per window (the
// same premultiplied BGRA layout as gfx.Surface, so the Surface aliases
// the DIB bits) and copied to the window with BitBlt, damage rectangles
// only when given. After Present the next frame waits for the compositor's
// clock (frameclock.go), or for a timer when that doesn't run. During a live
// resize each new size is drawn at once.
//
// Known limits: during a live resize the app's code runs while Windows is
// inside the drag, so an app that takes long over a frame makes the drag
// stutter. Other modal loops (the
// system menu, window menus) still stop drawing until they end. Input
// methods compose inline (ime_windows.go). Popups are in
// popup_windows.go, OLE drag and drop is in dnd_windows.go and the UI
// Automation hook is in uiahook_win.go.

func newBackend(a *App) (backend, error) {
	b, err := newWin32(a)
	if err != nil {
		return nil, err
	}
	return winApp{b}, nil
}

const (
	className   = "RaduiWindow"
	msgWake     = win32.WM_APP + 1
	msgLateDrop = win32.WM_APP + 2 // a drop's files are to be fetched, or have come, to msgWin
	modalTimer  = 1                // drives the app during a live resize or move
)

var (
	procOnce  sync.Once
	wndProc   uintptr
	procErr   error
	hwndTable sync.Map // win32.HWND -> msgHandler

	// creating holds the handlers of windows being created, by the
	// token passed to CreateWindowEx as lpParam; WM_NCCREATE reads it
	// back from CREATESTRUCT.lpCreateParams. One shared variable mixed
	// up windows that two Apps' UI threads created at once (radui-go
	// issue #178).
	creating     sync.Map // uintptr token -> msgHandler
	creatingNext atomic.Uintptr
)

// createWindow calls create with a token that makes globalProc give the
// new window's messages, from WM_NCCREATE on, to mh.
func createWindow(mh msgHandler, create func(token uintptr) (win32.HWND, error)) (win32.HWND, error) {
	tok := creatingNext.Add(1)
	creating.Store(tok, mh)
	defer creating.Delete(tok)
	return create(tok)
}

// creatingFor returns the handler of the window being created with
// token tok, or nil.
func creatingFor(tok uintptr) msgHandler {
	if v, ok := creating.Load(tok); ok {
		return v.(msgHandler)
	}
	return nil
}

// msgHandler is a window that handles its own messages.
type msgHandler interface {
	handle(h win32.HWND, msg uint32, wp, lp uintptr) (uintptr, bool)
}

func globalProc(h win32.HWND, msg uint32, wp, lp uintptr) uintptr {
	var mh msgHandler
	if v, ok := hwndTable.Load(h); ok {
		mh = v.(msgHandler)
	} else if msg == win32.WM_NCCREATE {
		if mh = creatingFor(win32.CreateParams(lp)); mh != nil {
			hwndTable.Store(h, mh)
		}
	}
	if mh != nil {
		watchPopups(mh, msg, wp) // popup_windows.go
		// Top-level windows and popups (registered as their popupProc):
		// UI Automation (uiahook_win.go). A popup the adapter was told
		// about is a fragment root of its own (radgo #36).
		var hooked, popup bool
		switch mh.(type) {
		case *winWindow:
			hooked = true
		case *popupProc:
			hooked, popup = true, true
		case closedWindow: // windialog_windows.go
			hooked, popup = true, mh.(closedWindow).popup
		}
		if hooked {
			if r, done := uiaHookFor(uintptr(h), msg, wp, lp, popup); done {
				return r
			}
		}
		if r, done := mh.handle(h, msg, wp, lp); done {
			return r
		}
	}
	if msg == win32.WM_NCDESTROY {
		hwndTable.Delete(h)
	}
	return win32.DefWindowProc(h, msg, wp, lp)
}

// GetMessageTime is when the message being handled was posted, in
// milliseconds since the system started; radlib has no wrapper.
var procGetMessageTime = win32.NewDLL("user32.dll").Proc("GetMessageTime")

type winBackend struct {
	app     *App
	inst    win32.HINSTANCE
	msgWin  win32.HWND // message-only: wake-ups, clipboard owner, settings
	windows []*winWindow
	cursors map[Cursor]win32.HCURSOR
	custom  map[winCursorKey]win32.HCURSOR // custom cursors by scale (winpointerlock_windows.go)
	primary string
	desk    *winDesktop

	sessionWin win32.HWND // hidden, for the end of the session (winsession_windows.go)
	end        endSession

	refreshes frameClock

	clock msClock // of scroll events

	renderers  renderDisplays[render.Display]
	renderWake chan struct{} // a Renderer may be ready (winrender_windows.go)

	focus    *winWindow
	keysDown []keyDown
	surr     uint16 // pending high surrogate of WM_CHAR
	closed   bool

	caretOwner     *winWindow // has the hidden system caret (ime_windows.go)
	caretW, caretH int32

	ui    *uiThread
	modal int  // windows inside a size/move modal loop, or a drag or file dialog of ours
	com   bool // the UI thread holds a COM apartment (comInit)

	lastMons []Monitor // the monitor list last reported

	// Drag and drop (dnd_windows.go).
	ole      bool     // OLE is initialised on the UI thread
	oleDepth int      // inside DoDragDrop or an OLE callback that yields
	drag     *winDrag // a drag StartDrag prepared, for pump to run
	drops    dropFolder
	fetches  []func() // drops whose files are to be fetched (dnd_async_windows.go)
	dragging bool     // DoDragDrop is running
	running  *winDrag // the drag it runs

	// File dialogs (windialog_windows.go).
	dialogs []*winDialog // to run, in order
	dialog  *winDialog   // the one open now

	dropHelperObj   uintptr // IDropTargetHelper, 0 for none
	dropHelperTried bool    // dropHelper tried to make it
}

type keyDown struct {
	code   uint32
	key    Key
	layout KeyLayout // at the press
}

// msgWindow handles the message-only window's messages.
type msgWindow struct{ b *winBackend }

// newWin32 starts the UI thread and makes the backend on it.
func newWin32(a *App) (*winBackend, error) {
	ui := newUIThread()
	var b *winBackend
	var err error
	ui.call(func() { b, err = setupWin32(a, ui) })
	if err != nil {
		ui.stop(func() {})
		return nil, err
	}
	return b, nil
}

func setupWin32(a *App, ui *uiThread) (*winBackend, error) {
	procOnce.Do(func() {
		// Per-monitor DPI (v2 scales the non-client area too); failure
		// means an older Windows or a manifest that already chose.
		_ = win32.SetProcessDpiAwarenessContext(win32.DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)
		wndProc = win32.NewWndProc(globalProc)
		inst := win32.GetModuleHandle()
		arrow, _ := win32.LoadCursor(0, win32.MakeIntResource(win32.IDC_ARROW))
		icon, _ := win32.LoadIcon(inst, win32.MakeIntResource(1)) // the app's own icon, if it embeds one
		if icon == 0 {
			icon, _ = win32.LoadIcon(0, win32.MakeIntResource(win32.IDI_APPLICATION))
		}
		_, err := win32.RegisterClassEx(&win32.WndClassEx{
			Style: win32.CS_HREDRAW | win32.CS_VREDRAW | win32.CS_DBLCLKS, WndProc: wndProc,
			Instance: inst, Cursor: arrow, Icon: icon, ClassName: win32.UTF16Ptr(className),
		})
		if err != nil {
			procErr = fmt.Errorf("window: RegisterClassEx: %w", err)
		}
	})
	if procErr != nil {
		return nil, procErr
	}
	b := &winBackend{app: a, inst: win32.GetModuleHandle(), cursors: map[Cursor]win32.HCURSOR{}, ui: ui, renderWake: make(chan struct{}, 1)}
	ui.pump = b.pump
	b.refreshes.refresh, b.refreshes.wake = waitForRefresh, b.wake
	h, err := createWindow(&msgWindow{b}, func(tok uintptr) (win32.HWND, error) {
		return win32.CreateWindowEx(0, className, "", 0, 0, 0, 0, 0, win32.HWND(win32.HWND_MESSAGE), 0, b.inst, tok)
	})
	if err != nil {
		return nil, fmt.Errorf("window: message window: %w", err)
	}
	b.com = comInit() // for the file dialogs (#86); failure only makes them slower
	b.msgWin = h
	b.ole = oleInit() // drag and drop; off if the thread has another apartment
	b.drops.alive = processAlive
	return b, nil
}

func (m *msgWindow) handle(h win32.HWND, msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case win32.WM_TIMER:
		m.b.dialogTick()
		return 0, true
	case msgWake:
		// App.Post or a refresh of the screen during a live resize. Windows
		// hands out posted messages before input, so with slow frames,
		// each of which has the next refresh post one, the resize would
		// hear nothing of the mouse. The loop's timer comes after input.
		if m.b.modal == 0 || !inputWaits() {
			m.b.modalTick()
		}
		return 0, true
	case msgLateDrop:
		m.b.startFetches()
		m.b.lateDropsDone()
		m.b.modalTick()
		return 0, true
	}
	return 0, false
}

// inputWaits reports whether the UI thread has input to read. Wine doesn't
// know touch and pens there and refuses a question that has them.
func inputWaits() bool {
	return win32.QueueStatus(win32.QS_KEY|win32.QS_MOUSEMOVE|win32.QS_MOUSEBUTTON|win32.QS_RAWINPUT) != 0 ||
		win32.QueueStatus(win32.QS_TOUCH|win32.QS_POINTER) != 0
}

func (b *winBackend) wake() { _ = win32.PostMessage(b.msgWin, msgWake, 0, 0) }

func (b *winBackend) close() {
	if b.closed {
		return
	}
	b.closed = true
	for len(b.windows) > 0 {
		b.windows[0].close()
	}
	b.renderers.close()
	b.freeCustomCursors()
	b.cancelDrag()
	b.drops.remove() // the files of drops and drags out
	b.startFetches()
	b.dialogs = nil
	if b.dialog == nil { // else its timer still has to close the dialog (runDialog)
		win32.DestroyWindow(b.msgWin)
	}
	if !b.end.busy { // else it goes when the message is answered
		b.closeSession()
	}
	// Inside DoDragDrop or an OLE callback (the app closed from a yield
	// there) OLE is still in use; pump uninitialises it, then COM, when it returns
	// on quit, back at the top level (oleDone).
	b.oleDone()
}

// pump runs on the UI thread for the app's wait (b.ui.wait): it drains
// the thread's message queue, then waits for more messages, the wait's
// timeout or the next frame a window waits for. A modal loop inside
// DispatchMessage may answer the wait and take a newer one (modalTick);
// pump then goes on for that one.
func (b *winBackend) pump() error {
	if b.sessionWin == 0 && !b.closed {
		b.openSession()
	}
	var m win32.Msg
	for {
		if b.drag != nil && !b.ui.quit {
			b.runDrag() // dnd_windows.go: DoDragDrop's modal loop
		}
		if len(b.dialogs) > 0 && !b.ui.quit {
			b.runDialog() // windialog_windows.go: the dialog's modal loop
		}
		for !b.ui.quit && win32.PeekMessage(&m, 0, 0, 0, win32.PM_REMOVE) {
			if m.Message == win32.WM_QUIT {
				continue
			}
			win32.TranslateMessage(&m)
			win32.DispatchMessage(&m)
		}
		if b.ui.quit {
			b.oleDone() // OLE's calls into us have all returned
			return nil
		}
		next, ok := b.ready()
		if ok {
			return nil
		}
		ms := uint32(win32.INFINITE)
		if next >= 0 {
			ms = uint32(min(next.Milliseconds()+1, math.MaxInt32))
		}
		if _, err := win32.MsgWaitForMultipleObjectsEx(nil, ms, win32.QS_ALLINPUT, win32.MWMO_INPUTAVAILABLE); err != nil {
			return fmt.Errorf("window: wait: %w", err)
		}
	}
}

// ready marks the windows whose next frame is due and reports whether
// the app's wait should be answered now; if not, next is how long until
// it should be at the latest (negative: no limit).
func (b *winBackend) ready() (next time.Duration, ok bool) {
	b.app.takePosted() // App.Post's wake-up only ends the wait if the events are queued
	now, at := time.Now(), refreshTime()
	next = b.ui.wait.left(now)
	for _, ww := range b.windows {
		ww.pollRender()
		if !ww.pace.waiting {
			continue
		}
		if left, due := ww.pace.due(&b.refreshes, at); due {
			ww.w.frameReady = true
		} else if next < 0 || left < next {
			next = left
		}
	}
	ok = b.ui.wait.expired(now) || len(b.app.queue) > 0 || b.app.frameDue() || b.app.nothingToWaitFor()
	return next, ok
}

// modalTick runs on the UI thread inside a size/move modal loop: when
// the app is waiting and its wait is ready, it lets the app run until it
// polls again (uiThread.yield).
func (b *winBackend) modalTick() {
	if b.modal == 0 || !b.ui.waiting {
		return
	}
	if _, ok := b.ready(); ok {
		b.ui.yield()
	}
}

// --- windows ---

type winWindow struct {
	b     *winBackend
	w     *Window
	hwnd  win32.HWND
	style uint32
	opts  Options
	// exStyle is the extended style, own the owned-window state
	// (win32owned_windows.go).
	exStyle uint32
	own     winOwned

	// framebuffer: a DIB section selected into a memory DC
	dib       win32.HBITMAP
	memDC     win32.HDC
	oldBmp    win32.HGDIOBJ
	surf      *gfx.Surface
	client    image.Point // the size of the window's content, at most a pixel less than the framebuffer's
	fbW, fbH  int
	presented bool
	drawn     bool // a frame has been shown, by either path

	gpu  winRender // winrender_windows.go
	pace framePace

	cursor    Cursor
	plock     winLock // pointer lock (winpointerlock_windows.go)
	inContent bool
	// mouseTrack is the TrackMouseEvent leave tracking that is armed: none,
	// over the client area, or over the non-client area (a custom title
	// bar's maximize button, which is content to the app). rearmed: a
	// leave was taken for a move between the two (hoverStays) and no
	// move has come since.
	mouseTrack mouseTrack
	rearmed    bool
	held       []Button
	custom     bool                 // the app draws the title bar (wintitlebar_windows.go)
	bare       bool                 // no decorations
	ups        releases[winRelease] // for a late StartDrag (dnd_late.go)
	lastX      float64
	lastY      float64

	// showMax is what SetMaximized asked of a hidden window, for show: 1 to
	// maximize it, -1 to restore it. ShowWindow does neither without
	// showing the window.
	showMax    int8
	fullscreen bool
	savedStyle uint32
	savedPlace win32.WindowPlacement
	destroyed  bool
	sizeMove   bool // inside a size/move modal loop
	ownerDown  bool // hidden by Windows while its owner is minimized

	// Input methods (ime_windows.go), UI thread only.
	ime   imeGate        // whether the input method is attached
	text  *TextInputSpec // the field with text input on; nil when off or a password field
	track imeTrack       // the preedit last sent

	popup *popupState // nil for a top-level window (popup_windows.go)
	drop  *dropTarget // its IDropTarget, nil without OLE (dnd_windows.go)

	fx winEffects // see-through and blurred (wineffects_windows.go)
	// cornersTold is the DWMWCP value Windows has (corners_windows.go).
	cornersTold uint32
	hmon        win32.HMONITOR // the monitor last seen (winmonitor_windows.go)
	subpix      atomic.Uint32  // the Subpixel last seen (winsubpixel_windows.go)
	icons       [2]win32.HICON // small and big icons from SetIcon, or 0
}

func (b *winBackend) newWindow(w *Window, o Options) (*winWindow, error) {
	if b.sessionWin == 0 {
		b.openSession()
	}
	ww := &winWindow{b: b, w: w, opts: o, custom: w.customTitle, bare: w.undecorated, style: win32.WS_OVERLAPPEDWINDOW, exStyle: win32.WS_EX_APPWINDOW, pace: framePace{interval: time.Second / 60}}
	scale := float64(win32.GetDpiForSystem()) / 96
	owner, ownerDPI := ww.ownedSetup(o)
	if ownerDPI > 0 {
		scale = float64(ownerDPI) / 96 // created on the owner's monitor
	}
	if o.Positioned { // toolwindow.go: created on the monitor of the point
		if s, ok := b.startScale(o.ScreenX, o.ScreenY); ok {
			scale = s
		}
	}
	r := win32.Rect{Right: int32(scaled(o.Width, scale)), Bottom: int32(scaled(o.Height, scale))}
	ww.adjustRect(&r, uint32(scale*96))
	x, y := ww.ownedPlace(r.Width(), r.Height())
	if o.Positioned {
		x, y = int32(math.Round(float64(o.ScreenX)*scale)), int32(math.Round(float64(o.ScreenY)*scale))
	}
	h, err := createWindow(ww, func(tok uintptr) (win32.HWND, error) {
		return win32.CreateWindowEx(ww.exStyle, className, o.Title, ww.style,
			x, y, r.Width(), r.Height(), owner, 0, b.inst, tok)
	})
	if err != nil {
		return nil, fmt.Errorf("window: CreateWindowEx: %w", err)
	}
	ww.hwnd = h
	ww.detachIME() // until EnableTextInput
	b.windows = append(b.windows, ww)
	w.scale = float64(win32.GetDpiForWindow(h)) / 96
	if w.scale != scale { // created on a monitor with another DPI
		r = win32.Rect{Right: int32(scaled(o.Width, w.scale)), Bottom: int32(scaled(o.Height, w.scale))}
		ww.adjustRect(&r, uint32(w.scale*96))
		_ = win32.SetWindowPos(h, 0, 0, 0, r.Width(), r.Height(), win32.SWP_NOMOVE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
	}
	if owner == 0 && !o.Positioned {
		ww.fitToWork()
	}
	if ww.custom || ww.bare {
		// The first WM_NCCALCSIZE came before ww handled messages.
		_ = win32.SetWindowPos(h, 0, 0, 0, 0, 0, win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOZORDER|win32.SWP_NOACTIVATE|win32.SWP_FRAMECHANGED)
	}
	ww.refreshRate()
	if b.desk != nil {
		b.desk.styleWindow(ww)
	}
	show := int32(win32.SW_SHOWNORMAL)
	if o.Maximized {
		show = win32.SW_SHOWMAXIMIZED // CreateWindowEx's rectangle is what it goes back to
	}
	// Before the window shows: until then Windows shows it opaque, and
	// with its first frame only if that is when it is told (#507).
	w.translucent = o.Translucent
	ww.applyEffects()
	ww.applyCorners()
	win32.ShowWindow(h, show)
	win32.UpdateWindow(h)
	ww.holdOwner()
	w.width, w.height = 0, 0 // so sync reports the first size
	ww.sync()
	w.wantFrame()
	return ww, nil
}

// fitToWork keeps a new window that Windows placed inside the work area.
func (ww *winWindow) fitToWork() {
	r, err := win32.GetWindowRect(ww.hwnd)
	if err != nil {
		return
	}
	// The monitor Windows chose holds the top left; most of a window that
	// is too large may lie on the one next to it.
	mi, err := win32.GetMonitorInfo(win32.MonitorFromPoint(win32.Point{X: r.Left, Y: r.Top}, win32.MONITOR_DEFAULTTONEAREST))
	if err != nil {
		return
	}
	if f := fitWork(r, mi.Work); f != r {
		_ = win32.SetWindowPos(ww.hwnd, 0, f.Left, f.Top, f.Width(), f.Height(), win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
	}
}

// refreshRate paces frames at the window's monitor refresh rate.
func (ww *winWindow) refreshRate() {
	if m, ok := ww.monitor(); ok && m.RefreshHz >= 24 && m.RefreshHz <= 1000 {
		ww.pace.interval = time.Duration(float64(time.Second) / m.RefreshHz)
	}
}

// sync reads the client size and reports changes.
func (ww *winWindow) sync() {
	if ww.destroyed {
		return
	}
	rc, err := win32.GetClientRect(ww.hwnd)
	if err != nil || win32.IsIconic(ww.hwnd) {
		ww.offScreen()
		ww.syncState()
		return
	}
	ww.client = image.Pt(int(rc.Width()), int(rc.Height()))
	w := ww.w
	nw := logicalSize(int(rc.Width()), w.scale)
	nh := logicalSize(int(rc.Height()), w.scale)
	if nw != w.width || nh != w.height {
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, nw, nh, fw, fh})
		w.wantFrame()
		if ww.sizeMove {
			// Windows shows the new size as soon as this message is dealt
			// with, so the frame must not wait for the next refresh. The
			// mouse waits meanwhile, so there are no more sizes than frames.
			ww.pace.waiting = false
		}
	}
	ww.syncState()
	ww.checkMonitor()
}

func (ww *winWindow) syncState() {
	ww.w.setState(WindowState{
		Maximized:  !ww.fullscreen && win32.IsZoomed(ww.hwnd),
		Fullscreen: ww.fullscreen,
		Minimized:  win32.IsIconic(ww.hwnd),
	})
	ww.w.setSuspended(win32.IsIconic(ww.hwnd) || ww.ownerDown)
}

// pos converts client pixels to logical coordinates.
func (ww *winWindow) pos(x, y int32) (float64, float64) {
	return float64(x) / ww.w.scale, float64(y) / ww.w.scale
}

func (ww *winWindow) handle(h win32.HWND, msg uint32, wp, lp uintptr) (uintptr, bool) {
	b, w := ww.b, ww.w
	if r, ok := ww.pointerInput(msg, wp, lp); ok { // touch, pen and pinch (winpointer_windows.go)
		return r, true
	}
	if ww.lockInput(msg, lp) { // pointer lock (winpointerlock_windows.go)
		return 0, true
	}
	if r, done := ww.imeMessage(h, msg, wp, lp); done {
		return r, true
	}
	if r, done := ww.titleBarMessage(h, msg, wp, lp); done { // Options.CustomTitleBar (wintitlebar_windows.go)
		return r, true
	}
	switch msg {
	case win32.WM_CLOSE:
		b.app.push(CloseEvent{w})
		return 0, true
	case wmQueryEndSession, wmEndSession:
		return b.endSessionMessage(msg, wp, lp), true
	case win32.WM_CREATE:
		// Every window of the backend, top-level or popup, is a drop
		// target from its creation on (dnd_windows.go); registering
		// here rather than after CreateWindowEx covers every kind of
		// window without each creator remembering to.
		ww.hwnd = h
		ww.registerDrop()
		return 0, false
	case win32.WM_DESTROY:
		ww.endSizeMove()
		ww.revokeDrop() // also for windows Windows destroys with their owner
		ww.destroyed = true
		return 0, true
	case win32.WM_ERASEBKGND:
		return 1, true // every pixel is ours
	case win32.WM_PAINT:
		var ps win32.PaintStruct
		dc := win32.BeginPaint(h, &ps)
		painted := ww.repaint(dc)
		ww.paint(dc)
		win32.EndPaint(h, &ps)
		if ww.presented || painted {
			w.frameReady = true // the last frame was put back
		} else {
			w.wantFrame()
		}
		return 0, true
	case win32.WM_SIZE:
		ww.sync()
		ww.cover()
		b.modalTick() // so the app draws the new size before it is painted
		return 0, true
	case wmShowWindow:
		if down := winOwnerDown(ww.ownerDown, lp); down != ww.ownerDown {
			ww.ownerDown = down
			w.setSuspended(down || win32.IsIconic(h))
		}
		return 0, false // DefWindowProc hides or shows it
	case win32.WM_ENTERSIZEMOVE:
		if !ww.sizeMove {
			ww.sizeMove, ww.gpu.hasEdge = true, false
			b.modal++
			ms := uint32(max(ww.pace.interval.Milliseconds(), 1))
			_ = win32.SetTimer(h, modalTimer, ms) // without it the app draws only on WM_SIZE
		}
		return 0, true
	case win32.WM_EXITSIZEMOVE:
		ww.endSizeMove()
		return 0, true
	case win32.WM_TIMER:
		if wp == modalTimer || wp == dragTimer {
			if wp == dragTimer && b.running != nil {
				b.running.nudge.ticked.Store(true)
			}
			b.modalTick()
			return 0, true
		}
		if wp == missedTimer {
			ww.repeatMissed()
			return 0, true
		}
	case win32.WM_GETMINMAXINFO:
		ww.minMax(h, win32.FromLParam[win32.MinMaxInfo](lp))
		return 0, true
	case win32.WM_DPICHANGED:
		s := float64(win32.HIWORD(wp)) / 96
		if s > 0 && s != w.scale {
			w.scale = s
			b.app.push(ScaleEvent{w, s})
			w.width = -1 // report the new framebuffer size
		}
		r := win32.FromLParam[win32.Rect](lp)
		win32.SetWindowPos(h, 0, r.Left, r.Top, r.Width(), r.Height(), win32.SWP_NOZORDER|win32.SWP_NOACTIVATE)
		ww.sync()
		b.checkMonitors()
		ww.placeIME()
		return 0, true
	case win32.WM_SETTINGCHANGE:
		// Every top-level window gets it, but not msgWin: broadcasts
		// don't reach message-only windows.
		if b.desk != nil {
			b.desk.refresh()
		}
		ww.updateSubpixel() // ClearType switched on or off
	case wmDisplayChange:
		b.checkMonitors()
		ww.refreshRate()
		ww.updateSubpixel() // the screen may be turned
	case win32.WM_MOVE:
		ww.checkMonitor()
	case win32.WM_SETFOCUS:
		b.focus = ww
		ww.placeIME() // takes the system caret
		w.focused = true
		b.app.push(FocusEvent{w, true})
		return 0, true
	case win32.WM_KILLFOCUS:
		b.releaseKeys(ww)
		b.dropCaret(ww)
		if b.focus == ww {
			b.focus = nil
		}
		w.focused = false
		b.app.push(FocusEvent{w, false})
		return 0, true
	case win32.WM_SETCURSOR:
		if win32.LOWORD(lp) == win32.HTCLIENT {
			ww.applyCursor()
			return 1, true
		}
	case win32.WM_MOUSEMOVE:
		if b.running != nil && b.running.nudge.is(msg, wp, lp) {
			return 0, true // not the mouse
		}
		x, y := ww.pos(win32.XLParam(lp), win32.YLParam(lp))
		ww.trackLeave(h, trackClient)
		ww.pointerAt(x, y)
		return 0, true
	case win32.WM_MOUSELEAVE:
		if ww.mouseTrack == trackClient {
			ww.mouseTrack = trackNone
		}
		if ww.hoverStays(h, trackClient) {
			return 0, true
		}
		if ww.inContent && len(ww.held) == 0 {
			b.app.push(PointerEvent{w, PointerLeave, ww.lastX, ww.lastY, b.mods()})
		}
		ww.inContent = false
		return 0, true
	case win32.WM_LBUTTONDOWN, win32.WM_LBUTTONDBLCLK:
		ww.button(ButtonLeft, true, lp)
		return 0, true
	case win32.WM_LBUTTONUP:
		ww.button(ButtonLeft, false, lp)
		return 0, true
	case win32.WM_RBUTTONDOWN, win32.WM_RBUTTONDBLCLK:
		ww.button(ButtonRight, true, lp)
		return 0, true
	case win32.WM_RBUTTONUP:
		ww.button(ButtonRight, false, lp)
		return 0, true
	case win32.WM_MBUTTONDOWN, win32.WM_MBUTTONDBLCLK:
		ww.button(ButtonMiddle, true, lp)
		return 0, true
	case win32.WM_MBUTTONUP:
		ww.button(ButtonMiddle, false, lp)
		return 0, true
	case win32.WM_XBUTTONDOWN, win32.WM_XBUTTONDBLCLK, win32.WM_XBUTTONUP:
		btn := ButtonBack
		if win32.HIWORD(wp) == win32.XBUTTON2 {
			btn = ButtonForward
		}
		ww.button(btn, msg != win32.WM_XBUTTONUP, lp)
		return 1, true
	case win32.WM_CAPTURECHANGED:
		// Another window took the mouse while buttons were held: report
		// the releases the app will not otherwise see, at lostPos, so
		// that nothing takes them for a click or a drop.
		if win32.HWND(lp) != h {
			for len(ww.held) > 0 {
				btn := ww.held[len(ww.held)-1]
				ww.held = ww.held[:len(ww.held)-1]
				b.app.push(ButtonEvent{w, btn, false, lostPos, lostPos, b.mods()})
				if len(ww.held) == 0 {
					ww.ups.add(b.app, false, winRelease{})
				}
			}
			if !ww.inContent {
				b.app.push(PointerEvent{w, PointerLeave, ww.lastX, ww.lastY, b.mods()})
			}
		}
		return 0, true
	case win32.WM_MOUSEWHEEL, win32.WM_MOUSEHWHEEL:
		d := int(win32.WheelDelta(wp))
		p := win32.ScreenToClient(h, win32.Point{X: win32.XLParam(lp), Y: win32.YLParam(lp)})
		x, y := ww.pos(p.X, p.Y)
		v := float64(d) / win32.WHEEL_DELTA
		t, _, _ := procGetMessageTime.Call() // of the message being handled
		ev := ScrollEvent{Window: w, Precise: d%win32.WHEEL_DELTA != 0, X: x, Y: y, Mods: b.mods(), Time: b.clock.at(uint32(t))}
		if msg == win32.WM_MOUSEWHEEL {
			ev.DY = -v // the wheel turned away from the user scrolls up
		} else {
			ev.DX = v
		}
		b.app.push(ev)
		return 0, true
	case win32.WM_KEYDOWN, win32.WM_SYSKEYDOWN, win32.WM_KEYUP, win32.WM_SYSKEYUP:
		pressed := msg == win32.WM_KEYDOWN || msg == win32.WM_SYSKEYDOWN
		b.keyMessage(ww, wp, lp, pressed)
		if msg == win32.WM_SYSKEYDOWN || msg == win32.WM_SYSKEYUP {
			return 0, false // Alt+F4 and the system menu
		}
		return 0, true
	case win32.WM_CHAR: // of no key: takeChars has those
		b.pushText(ww, b.char(uint16(wp)))
		return 0, true
	case win32.WM_SYSCHAR:
		return 0, true // Alt+letter is a shortcut, not text, and must not beep
	case win32.WM_SYSCOMMAND:
		// Alt alone would open the system menu and steal the keyboard;
		// keep Alt+Space, which opens it on purpose.
		if wp&0xFFF0 == win32.SC_KEYMENU && lp != ' ' {
			return 0, true
		}
	}
	return 0, false
}

func (ww *winWindow) endSizeMove() {
	if ww.sizeMove {
		ww.sizeMove = false
		ww.b.modal--
		_ = win32.KillTimer(ww.hwnd, modalTimer)
	}
}

// paint shows the last frame presented, for WM_PAINT. Where the window
// is larger than that frame (it grew and the app has not drawn the new
// size yet), the rest is filled with the colour of the frame's bottom
// right pixel rather than left black.
func (ww *winWindow) paint(dc win32.HDC) {
	if !ww.drawn && ww.fx.translucent {
		// Windows starts a window's picture white; a translucent one is
		// to show what is behind until its first frame (#507).
		// Not while the card's driver hangs, as for every draw here:
		// GDI would wait for it.
		r, ok := ww.gpu.r.(render.WindowsWindow)
		if ww.free() && !(ok && r.Late()) {
			if rc, err := win32.GetClientRect(ww.hwnd); err == nil {
				fillRects(dc, [][4]int{{0, 0, int(rc.Width()), int(rc.Height())}}, seeThrough)
			}
		}
		return
	}
	if !ww.presented || ww.memDC == 0 || ww.surf == nil {
		return
	}
	if !ww.free() {
		if ww.gpu.r == nil { // else its frame comes next, and mustn't be overtaken
			ww.gpu.aside = true
			ww.keep()
		}
		return
	}
	win32.BitBlt(dc, 0, 0, int32(ww.fbW), int32(ww.fbH), ww.memDC, 0, 0, win32.SRCCOPY)
	rc, err := win32.GetClientRect(ww.hwnd)
	if err != nil {
		return
	}
	rs := uncovered(ww.fbW, ww.fbH, int(rc.Width()), int(rc.Height()))
	if len(rs) == 0 {
		return
	}
	fill := edgeColor(ww.surf)
	if ww.fx.translucent {
		fill = seeThrough
	}
	fillRects(dc, rs, fill)
}

// seeThrough is black, which GDI writes without alpha: in a translucent
// window it shows what is behind.
const seeThrough = 0

// fillRects fills rects of left, top, right and bottom.
func fillRects(dc win32.HDC, rs [][4]int, color uint32) {
	brush, err := win32.CreateSolidBrush(color)
	if err != nil {
		return
	}
	for _, r := range rs {
		fillRect(dc, &win32.Rect{Left: int32(r[0]), Top: int32(r[1]), Right: int32(r[2]), Bottom: int32(r[3])}, brush)
	}
	win32.DeleteObject(win32.HGDIOBJ(brush))
}

// pointerAt tells the app that the pointer is over the content at x, y.
// Windows also sends a mouse move for a mouse at rest when a window over
// it changes, such as Narrator's frame around what has the focus. That is
// no movement and is not passed on: a menu that highlights what is under
// the pointer would take the highlight from the keyboard.
func (ww *winWindow) pointerAt(x, y float64) {
	kind := PointerMove
	if !ww.inContent {
		ww.inContent = true
		kind = PointerEnter
	} else if x == ww.lastX && y == ww.lastY {
		return
	}
	ww.lastX, ww.lastY = x, y
	ww.b.app.push(PointerEvent{ww.w, kind, x, y, ww.b.mods()})
}

func (ww *winWindow) button(btn Button, pressed bool, lp uintptr) {
	b, w := ww.b, ww.w
	x, y := ww.pos(win32.XLParam(lp), win32.YLParam(lp))
	ww.lastX, ww.lastY = x, y
	if pressed {
		ww.completeIME() // the commit goes to the field before the click moves the focus
		if len(ww.held) == 0 {
			win32.SetCapture(ww.hwnd)
		}
		ww.held = append(ww.held, btn)
		b.app.push(ButtonEvent{w, btn, true, x, y, b.mods()})
		return
	}
	for i := len(ww.held) - 1; i >= 0; i-- {
		if ww.held[i] == btn {
			ww.held = append(ww.held[:i], ww.held[i+1:]...)
			b.app.push(ButtonEvent{w, btn, false, x, y, b.mods()})
			if len(ww.held) == 0 {
				ww.released(btn, lp)
			}
			break
		}
	}
	if len(ww.held) == 0 && win32.GetCapture() == ww.hwnd {
		win32.ReleaseCapture()
		if x < 0 || y < 0 || x >= float64(w.width) || y >= float64(w.height) {
			ww.inContent = false
			b.app.push(PointerEvent{w, PointerLeave, x, y, b.mods()})
		}
	}
}

// minMax applies the size limits, in logical units, to the frame. h is
// the window's handle, which ww may not have yet.
func (ww *winWindow) minMax(h win32.HWND, mm *win32.MinMaxInfo) {
	o, s := ww.opts, ww.w.scale
	frame := func(cw, ch int) (int32, int32) {
		r := win32.Rect{Right: int32(scaled(cw, s)), Bottom: int32(scaled(ch, s))}
		ww.adjustRect(&r, uint32(s*96))
		return r.Width(), r.Height()
	}
	if o.MinWidth > 0 || o.MinHeight > 0 {
		x, y := frame(max(o.MinWidth, 1), max(o.MinHeight, 1))
		mm.MinTrackSize = win32.Point{X: x, Y: y}
		if mi, err := win32.GetMonitorInfo(win32.MonitorFromWindow(h, win32.MONITOR_DEFAULTTONEAREST)); err == nil {
			mm.MinTrackSize = limitMin(mm.MinTrackSize, mi.Work)
		}
	}
	if o.MaxWidth > 0 || o.MaxHeight > 0 {
		mw, mh := o.MaxWidth, o.MaxHeight
		if mw <= 0 {
			mw = 1 << 20
		}
		if mh <= 0 {
			mh = 1 << 20
		}
		x, y := frame(mw, mh)
		mm.MaxTrackSize = win32.Point{X: min(x, mm.MaxTrackSize.X*4), Y: min(y, mm.MaxTrackSize.Y*4)}
	}
}

func (ww *winWindow) setMaximized(on bool) {
	if ww.fullscreen {
		ww.setFullscreen(false)
	}
	if ww.w.hidden {
		if ww.showMax = -1; on {
			ww.showMax = 1
		}
		return
	}
	if on {
		win32.ShowWindow(ww.hwnd, win32.SW_MAXIMIZE)
	} else {
		win32.ShowWindow(ww.hwnd, win32.SW_RESTORE)
	}
	ww.sync()
}

// setFullscreen switches to a borderless window over the whole monitor,
// and back to the saved style and placement.
func (ww *winWindow) setFullscreen(on bool) {
	if on == ww.fullscreen {
		return
	}
	h := ww.hwnd
	if on {
		ww.savedStyle = uint32(win32.GetWindowLongPtr(h, win32.GWL_STYLE))
		ww.savedPlace, _ = win32.GetWindowPlacement(h)
		mi, err := win32.GetMonitorInfo(win32.MonitorFromWindow(h, win32.MONITOR_DEFAULTTONEAREST))
		if err != nil {
			return
		}
		ww.fullscreen = true
		win32.SetWindowLongPtr(h, win32.GWL_STYLE, uintptr(ww.savedStyle&^win32.WS_OVERLAPPEDWINDOW|win32.WS_POPUP))
		m := mi.Monitor
		flags := uint32(win32.SWP_NOOWNERZORDER | win32.SWP_FRAMECHANGED | win32.SWP_SHOWWINDOW)
		if ww.w.hidden {
			flags ^= win32.SWP_SHOWWINDOW | win32.SWP_NOACTIVATE // for show
		}
		win32.SetWindowPos(h, win32.HWND_TOP, m.Left, m.Top, m.Width(), m.Height(), flags)
	} else {
		ww.fullscreen = false
		// Whether it shows may have changed since.
		shows := uint32(win32.GetWindowLongPtr(h, win32.GWL_STYLE)) & win32.WS_VISIBLE
		win32.SetWindowLongPtr(h, win32.GWL_STYLE, uintptr(ww.savedStyle&^win32.WS_VISIBLE|shows))
		if ww.w.hidden {
			if ww.savedPlace.ShowCmd == win32.SW_SHOWMAXIMIZED {
				ww.showMax = 1
			}
			ww.savedPlace.ShowCmd = win32.SW_HIDE
		}
		win32.SetWindowPlacement(h, &ww.savedPlace)
		flags := uint32(win32.SWP_NOMOVE | win32.SWP_NOSIZE | win32.SWP_NOZORDER | win32.SWP_NOOWNERZORDER | win32.SWP_FRAMECHANGED)
		if ww.w.hidden {
			flags |= win32.SWP_NOACTIVATE
		}
		win32.SetWindowPos(h, 0, 0, 0, 0, 0, flags)
	}
	ww.sync()
}

func (ww *winWindow) minimize() {
	if !ww.w.hidden { // it would show in the task bar
		win32.ShowWindow(ww.hwnd, win32.SW_MINIMIZE)
	}
}

func (ww *winWindow) cursorHandle() win32.HCURSOR {
	b := ww.b
	if ww.cursor == CursorHidden || ww.plock.on {
		return 0
	}
	if ww.cursor.isCustom() {
		if c := b.customCursor(ww); c != 0 {
			return c
		}
		if c, ok := b.cursors[CursorDefault]; ok {
			return c // released, or the cursor could not be made
		}
	}
	if c, ok := b.cursors[ww.cursor]; ok {
		return c
	}
	id := cursorTable[resolveCursor(ww.cursor, func(c Cursor) bool { return cursorTable[c].idc != 0 })].idc
	c, _ := win32.LoadCursor(0, win32.MakeIntResource(id))
	b.cursors[ww.cursor] = c
	return c
}

func (ww *winWindow) applyCursor() { win32.SetCursor(ww.cursorHandle()) }

func (ww *winWindow) setCursor(c Cursor) {
	ww.cursor = c
	if ww.inContent {
		ww.applyCursor()
	}
}

func (ww *winWindow) setTitle(t string) { win32.SetWindowText(ww.hwnd, t) }

// --- framebuffer ---

func (ww *winWindow) framebuffer() (*gfx.Surface, error) {
	stopRender(ww)
	fw, fh := ww.w.FramebufferSize()
	fw, fh = max(fw, 1), max(fh, 1)
	if ww.surf != nil && ww.fbW == fw && ww.fbH == fh {
		win32.GdiFlush()
		return ww.surf, nil
	}
	ww.freeDIB()
	if ww.memDC == 0 {
		dc, err := win32.CreateCompatibleDC(0)
		if err != nil {
			return nil, fmt.Errorf("window: CreateCompatibleDC: %w", err)
		}
		ww.memDC = dc
	}
	dib, bits, err := newDIB(ww.memDC, fw, fh)
	if err != nil {
		return nil, fmt.Errorf("window: CreateDIBSection %dx%d: %w", fw, fh, err)
	}
	ww.dib = dib
	ww.oldBmp = win32.SelectObject(ww.memDC, win32.HGDIOBJ(dib))
	ww.surf = gfx.NewSurfaceFrom(bits, fw, fh, fw*4)
	ww.fbW, ww.fbH = fw, fh
	ww.presented = false
	return ww.surf, nil
}

// newDIB makes a bitmap with the first row at the top.
func newDIB(dc win32.HDC, w, h int) (win32.HBITMAP, []byte, error) {
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(w), Height: -int32(h),
		Planes: 1, BitCount: 32, Compression: win32.BI_RGB,
	}}
	return win32.CreateDIBSection(dc, &bi, win32.DIB_RGB_COLORS)
}

func (ww *winWindow) freeDIB() {
	if ww.dib == 0 {
		return
	}
	win32.SelectObject(ww.memDC, ww.oldBmp)
	win32.DeleteObject(win32.HGDIOBJ(ww.dib))
	// The Surface aliases the DIB's memory, which is now gone. Empty it
	// so that a caller still holding it from before a resize or Close
	// draws nothing instead of writing to freed memory.
	emptySurface(ww.surf)
	ww.dib, ww.surf = 0, nil
}

// One buffer: after a present the framebuffer holds the frame shown.
func (ww *winWindow) framebufferAge() int {
	fw, fh := ww.w.FramebufferSize()
	if ww.presented && ww.fbW == max(fw, 1) && ww.fbH == max(fh, 1) {
		return 1
	}
	return 0
}

func (ww *winWindow) previousFrame() *gfx.Surface {
	if ww.framebufferAge() == 1 {
		return ww.surf
	}
	return nil
}

func (ww *winWindow) present(damage []gfx.Rect) error {
	ww.gpu.wanted, ww.gpu.asked = ww.gpu.asked, false
	if ww.popup != nil {
		return ww.presentPopup()
	}
	if ww.gpu.canvas != nil {
		ww.presentRender(damage)
		return nil
	}
	if _, err := ww.framebuffer(); err != nil {
		return err
	}
	win32.GdiFlush()
	if !ww.free() {
		ww.gpu.aside, ww.presented = true, true
		ww.keep()
	} else if err := ww.copyOut(damage); err != nil {
		return err
	}
	ww.pace.wait(&ww.b.refreshes)
	return nil
}

// copyOut copies the framebuffer to the window.
func (ww *winWindow) copyOut(damage []gfx.Rect) error {
	if ww.applyEffects() {
		damage = nil
	}
	dc := win32.GetDC(ww.hwnd)
	if dc == 0 {
		return errors.New("window: GetDC failed")
	}
	if damage == nil || !ww.presented || ww.gpu.fresh {
		win32.BitBlt(dc, 0, 0, int32(ww.fbW), int32(ww.fbH), ww.memDC, 0, 0, win32.SRCCOPY)
	} else {
		s := ww.w.scale
		for _, r := range damage {
			x0 := max(int32(math.Floor(r.X*s))-1, 0)
			y0 := max(int32(math.Floor(r.Y*s))-1, 0)
			x1 := min(int32(math.Ceil((r.X+r.W)*s))+1, int32(ww.fbW))
			y1 := min(int32(math.Ceil((r.Y+r.H)*s))+1, int32(ww.fbH))
			if x1 > x0 && y1 > y0 {
				win32.BitBlt(dc, x0, y0, x1-x0, y1-y0, ww.memDC, x0, y0, win32.SRCCOPY)
			}
		}
	}
	win32.ReleaseDC(ww.hwnd, dc)
	ww.presented, ww.drawn, ww.gpu.fresh, ww.gpu.shown = true, true, false, false
	ww.gpu.kept, ww.gpu.aside = false, false
	return nil
}

func (ww *winWindow) pending() bool { return ww.pace.waiting }

func (ww *winWindow) close() {
	b := ww.b
	ww.dropLock()
	b.dropCaret(ww)
	if b.focus == ww {
		b.focus = nil
		b.keysDown = b.keysDown[:0]
	}
	if d := b.drag; d != nil && d.ww == ww {
		b.cancelDrag()
	}
	stopRender(ww)
	ww.freeDIB()
	if ww.memDC != 0 {
		win32.DeleteDC(ww.memDC)
		ww.memDC = 0
	}
	ww.releaseOwner() // before the window goes, so the owner is activated
	if !ww.destroyed {
		ww.revokeDrop()
		ww.destroyed = true
		if !b.keepForDialog(ww) {
			ww.destroy()
		}
	} else {
		ww.forgetHandle()
	}
	for i, x := range b.windows {
		if x == ww {
			b.windows = append(b.windows[:i], b.windows[i+1:]...)
			break
		}
	}
	if ww.w.renderer != nil {
		left := make([]*Window, 0, len(b.windows))
		for _, x := range b.windows {
			left = append(left, x.w)
		}
		b.renderers.drop(ww.w.renderer, left)
	}
}

// destroy destroys the native window of a closed winWindow.
func (ww *winWindow) destroy() {
	win32.DestroyWindow(ww.hwnd)
	ww.forgetHandle()
}

// forgetHandle runs once the native window is gone.
func (ww *winWindow) forgetHandle() {
	ww.freeIcons() // after the window that used them
	hwndTable.Delete(ww.hwnd)
}

func (ww *winWindow) exportHandle() string { return "" }

func (ww *winWindow) native() uintptr { return uintptr(ww.hwnd) }

// --- keyboard ---

func (b *winBackend) mods() Mods {
	var m Mods
	down := func(vk int32) bool { return win32.GetKeyState(vk) < 0 }
	if down(win32.VK_SHIFT) {
		m |= ModShift
	}
	if down(win32.VK_CONTROL) {
		m |= ModCtrl
	}
	if down(win32.VK_MENU) {
		m |= ModAlt
	}
	if down(win32.VK_LWIN) || down(win32.VK_RWIN) {
		m |= ModSuper
	}
	if win32.GetKeyState(win32.VK_CAPITAL)&1 != 0 {
		m |= ModCapsLock
	}
	if win32.GetKeyState(win32.VK_NUMLOCK)&1 != 0 {
		m |= ModNumLock
	}
	return m
}

func (b *winBackend) keyMessage(ww *winWindow, wp, lp uintptr, pressed bool) {
	vk := uint32(wp)
	scan := uint32(lp>>16) & 0xFF
	ext := lp&(1<<24) != 0
	code := scan
	if ext {
		code |= 0x100
	}
	if vk == win32.VK_PROCESSKEY || vk == win32.VK_PACKET {
		return // the input method has the key; its text follows as IMEEvents
	}
	key := winKey(vk, scan, ext)
	mods := b.mods() | winKeypadShift(vk, key)
	repeat := pressed && lp&(1<<30) != 0
	var layout KeyLayout
	if !pressed {
		found := false
		for i, k := range b.keysDown {
			if k.code == code {
				layout = k.layout
				b.keysDown = append(b.keysDown[:i], b.keysDown[i+1:]...)
				found = true
				break
			}
		}
		if !found && vk != win32.VK_SNAPSHOT { // Print Screen only sends key-up
			return
		}
		if vk == win32.VK_SNAPSHOT {
			b.app.push(KeyEvent{Window: ww.w, Key: key, Code: code, Pressed: true, Mods: b.mods(),
				Layout: KeyLayout{Position: scanPosition(code)}})
		}
	} else {
		// Read at presses only: TranslateMessage has just used up a dead
		// key pressed before, which would otherwise change the answer.
		layout = winLayout(win32.GetKeyboardLayout(0), vk, code, key, mods)
		if !repeat {
			b.keysDown = append(b.keysDown, keyDown{code, key, layout})
		}
	}
	text := ""
	if pressed {
		focus := win32.GetFocus()
		text = b.takeChars(ww)
		if win32.GetFocus() != focus {
			return // releaseKeys has let go of the key
		}
	} else {
		layout.Typed, layout.Consumed = 0, 0
	}
	b.app.push(KeyEvent{Window: ww.w, Key: key, Code: code, Pressed: pressed, Repeat: repeat, Mods: mods, Layout: layout})
	b.pushText(ww, text)
	// Both Shift keys up at once only report one release; check the other.
	if !pressed && vk == win32.VK_SHIFT {
		for _, k := range b.keysDown {
			if (k.key == KeyLeftShift || k.key == KeyRightShift) && win32.GetKeyState(win32.VK_SHIFT) >= 0 {
				b.keysDown = removeKey(b.keysDown, k.code)
				b.app.push(KeyEvent{Window: ww.w, Key: k.key, Code: k.code, Pressed: false, Mods: b.mods(),
					Layout: KeyLayout{Position: k.layout.Position}})
				break
			}
		}
	}
}

// winKeypadShift returns ModShift for a keypad digit or decimal key that
// navigates while Num Lock is on. Shift is then held, but Windows reports
// it released around such a key.
func winKeypadShift(vk uint32, key Key) Mods {
	digit := key >= KeyKP0 && key <= KeyKP9 && (vk < win32.VK_NUMPAD0 || vk > win32.VK_NUMPAD9)
	if (digit || key == KeyKPDecimal && vk == win32.VK_DELETE) && win32.GetKeyState(win32.VK_NUMLOCK)&1 != 0 {
		return ModShift
	}
	return 0
}

func removeKey(ks []keyDown, code uint32) []keyDown {
	for i, k := range ks {
		if k.code == code {
			return append(ks[:i], ks[i+1:]...)
		}
	}
	return ks
}

// releaseKeys reports keys still down as released when focus leaves.
func (b *winBackend) releaseKeys(ww *winWindow) {
	n := len(b.app.queue)
	for len(b.keysDown) > 0 {
		k := b.keysDown[len(b.keysDown)-1]
		b.keysDown = b.keysDown[:len(b.keysDown)-1]
		b.app.push(KeyEvent{Window: ww.w, Key: k.key, Code: k.code, Pressed: false,
			Layout: KeyLayout{Position: k.layout.Position, Plain: k.layout.Plain, Shifted: k.layout.Shifted}})
	}
	b.app.loseKeys(n)
	b.surr = 0
}

// takeChars returns the text of the key press that is being handled.
// TranslateMessage has put it into the queue as WM_CHARs, but other messages
// may be ahead of them there: posted ones, and those that other programs and
// Windows send, such as for a new size. KeyEvent promises that its text comes
// right behind it. PeekMessage handles sent messages first, so that their
// events come before the KeyEvent.
func (b *winBackend) takeChars(ww *winWindow) (text string) {
	var m win32.Msg
	for win32.PeekMessage(&m, ww.hwnd, win32.WM_CHAR, win32.WM_CHAR, win32.PM_REMOVE) {
		text += b.char(uint16(m.WParam))
	}
	return text
}

func (b *winBackend) pushText(ww *winWindow, text string) {
	if text != "" {
		b.app.push(TextEvent{ww.w, text})
	}
}

// char turns WM_CHAR's UTF-16 units into text, pairing surrogates.
func (b *winBackend) char(u uint16) string {
	var r rune
	switch {
	case utf16.IsSurrogate(rune(u)) && u < 0xDC00:
		b.surr = u
		return ""
	case utf16.IsSurrogate(rune(u)):
		if b.surr == 0 {
			return ""
		}
		r = utf16.DecodeRune(rune(b.surr), rune(u))
		b.surr = 0
	default:
		r = rune(u)
		b.surr = 0
	}
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
		return "" // Enter, Tab, Backspace and Ctrl+letter come as KeyEvents
	}
	// Ctrl+key alone is a shortcut; Ctrl+Alt (AltGr) types characters.
	if m := b.mods(); m.Has(ModCtrl) && !m.Has(ModAlt) {
		return ""
	}
	return string(r)
}

// --- clipboard ---

func (b *winBackend) setClipboard(primary bool, s string) {
	if primary {
		b.primary = s // no primary selection on Windows; keep it in the app
		return
	}
	_ = win32.SetClipboardText(b.msgWin, s)
}

func (b *winBackend) clipboard(primary bool) (string, bool) {
	if primary {
		return b.primary, b.primary != ""
	}
	s, ok, err := win32.ClipboardText(b.msgWin)
	if err != nil {
		return "", false
	}
	return s, ok
}
