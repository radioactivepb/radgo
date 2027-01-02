//go:build linux

package window

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radlib/sys/memfd"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
	"git.radon.win/radon/radgo/radui/platform/wayland/xkb/compose"
)

// The X11 backend, used where there is no Wayland compositor. The window
// manager draws the decorations, so the framebuffer is the whole window.
// Frames are copied to the window with MIT-SHM from a memfd when the
// server is local and supports it (SHM 1.2, AttachFd), and with core
// PutImage requests otherwise. The clipboard and primary selection are
// ICCCM selections (internal/x11.Selections); popups are
// override-redirect windows (x11popup_linux.go); pointer buttons, motion
// and smooth scrolling come from XInput 2 when the server has it
// (x11input_linux.go). X11 core has no frame callback, so a window
// becomes ready again one refresh period of its monitor after its last
// frame was presented, once the server has taken the pixels
// (x11monitor_linux.go). Drag and drop is XDND (x11dnd_linux.go). Input
// methods are IBus over D-Bus, which also reaches Fcitx5
// (x11ime_linux.go).

type x11Atoms struct {
	wmProtocols, wmDeleteWindow, netWMPing, netWMName, utf8String,
	netWMState, netWMStateMaxH, netWMStateMaxV, netWMStateFullscreen,
	netWMStateHidden, wmChangeState, netWMPid uint32
	netActiveWindow, netWMStateAbove uint32 // x11showhide_linux.go
	netWMStateDemandsAttention       uint32 // x11showhide_linux.go
}

type x11Backend struct {
	app    *App
	c      *x11.Conn
	scr    *x11.Screen
	visual x11.Visual
	cmap   uint32   // colormap for a non-default visual, or 0
	shm    *x11.Shm // nil once MIT-SHM is off for new buffers
	atoms  x11Atoms
	scale  float64 // from Xft.dpi

	// shmDone is MIT-SHM's ShmCompletion event code, or 0 when the
	// extension was never used. It stays set after b.shm goes nil, since
	// buffers attached before then keep sending ShmPutImage.
	shmDone uint8

	windows map[uint32]*x11Window

	// Keyboard.
	keys       x11Keymap
	compose    *compose.State
	detectable bool // XKB sends repeats without fake releases
	kbFocus    *x11Window
	keysDown   []uint8 // keycodes pressed while focused
	state      uint16  // modifier state of the latest input event
	// userTime is the server time of the latest key or button press,
	// for _NET_ACTIVE_WINDOW (x11showhide_linux.go).
	userTime uint32

	// Pointer.
	ptrFocus *x11Window
	// xi is XInput 2.1 or later, for smooth scrolling; nil without it,
	// and then the wheel is buttons 4 to 7 (x11input_linux.go).
	xi      *x11.XInput
	xiPtr   uint16 // the client pointer, which popups grab by default
	xiPress uint16 // the master of the latest XI2 button press, or 0
	xiGrab  uint16 // the master grabbed for a popup
	scroll  x11.Scroller
	clock   msClock // of scroll events
	// xiScrolls is the latest smooth scroll reported of each device, by
	// its source id, until its end.
	xiScrolls map[uint16]xiScroll
	// xiQuery is xi.QueryDevice; tests replace it, since Xvfb's devices
	// have no scroll valuators.
	xiQuery func(id uint16) ([]x11.DeviceInfo, error)

	cursorFont     uint32
	cursorFontName string // "cursor"; tests set a missing one
	noCursorFont   bool   // OpenFont of the cursor font failed
	cursors        map[Cursor]uint32
	plock          x11LockState // pointer lock and custom cursors (x11pointerlock_linux.go)

	// Popups, in the order they were opened.
	popups   []*x11Window
	patoms   x11PopupAtoms
	oatoms   x11OwnedAtoms // owned windows (x11owned_linux.go)
	argbCmap uint32
	grabber  *x11Window // the popup holding the grab
	ptrGrab  bool       // it holds the pointer
	// heldGrab is the window that has the pointer for the buttons held in
	// it, after a popup's grab that they were pressed under has ended.
	heldGrab *x11Window
	kbGrab   bool // it holds the keyboard

	// Monitors (x11monitor_linux.go). rr is nil without RandR 1.2;
	// monitors is never empty; rootW and rootH are the root window's
	// size; monDirty means the monitors must be read again.
	rr               *x11.RandR
	monitors         []x11.Monitor
	rootW, rootH     int
	monDirty         bool
	atomNames        map[uint32]string // monitor name atoms read so far
	atomIcon         uint32            // _NET_WM_ICON, once interned
	atomFrameExtents uint32            // _NET_FRAME_EXTENTS, once interned

	// sel serves and reads the clipboard and primary selection; without
	// it (it could not be set up) they stay inside the app.
	sel  *x11.Selections
	clip x11Clip
	// richClip is the data of SetClipboardData beyond text, nil after
	// SetClipboard (x11clipdata_linux.go).
	richClip *x11ClipData
	// dnd is XDND drag and drop (x11dnd_linux.go); off without sel.
	dnd x11Dnd
	// ime is the input method connection and its state (x11ime_linux.go).
	ime x11IMEState
}

type x11Window struct {
	b     *x11Backend
	w     *Window
	tbar  x11TitleBar // Options.CustomTitleBar (x11titlebar_linux.go)
	id    uint32
	gc    uint32
	depth uint8
	pop   *x11Popup // nil for a top-level window
	// usPos, usX and usY are the start position of Options.Positioned,
	// in root device pixels, kept in WM_NORMAL_HINTS (USPosition).
	usPos    bool
	usX, usY int
	// orgX and orgY are the window's root position, as last seen.
	orgX, orgY int
	// rootX and rootY are a top-level's root position as read in the
	// batch of its last ConfigureNotify, and mon the monitor it is on;
	// geomDirty means it was configured since (x11monitor_linux.go).
	rootX, rootY int
	mon          x11.Monitor
	geomDirty    bool
	// rootFresh means topMoved has just read rootX and rootY, so the
	// next findMonitor need not ask the server again. It is always used
	// by the updateMonitors at the end of the same dispatch. The read is
	// at least as new as every event in the batch, because the server
	// answers requests in order.
	rootFresh bool

	pxW, pxH   int // window size in device pixels
	minW, minH int // logical
	maxW, maxH int

	buf      *x11Buffer
	drawing  bool // framebuffer handed out, not yet presented
	presents uint64
	age      int
	full     bool      // the next present must send everything
	exposed  []x11Rect // lost areas not yet put back

	frameWait bool      // a frame is presented and not yet paced out
	beat      time.Time // when the frame after the last one is due
	fence     x11.Fence // the server has handled the frame once this is done
	fenceDone bool
	readyAt   time.Time

	cursor    Cursor
	inside    bool
	held      []Button
	ups       releases[x11Release] // for a late StartDrag (dnd_late.go)
	maximized bool
	fullscr   bool
	hidden    bool

	// Hide and Show (x11showhide_linux.go): withdrawn while hidden,
	// keptState the _NET_WM_STATE atoms at Hide, above SetKeepAbove's.
	withdrawn bool
	keptState []uint32
	urgent    bool // WM_HINTS has UrgencyHint set
	above     bool

	tiSpec *TextInputSpec // the focused field, from EnableTextInput
}

type x11Buffer struct {
	w, h   int
	data   []byte
	shared bool // data is a shared mapping attached with MIT-SHM
	shm    *x11.Shm
	seg    uint32
	busy   bool // the server may still read it (MIT-SHM)
	// putSeq is the sequence number of the last ShmPutImage, whose
	// completion event alone marks the buffer idle: an older put's
	// late event must not.
	putSeq uint64
	// idle is a fence sent after the last ShmPutImage: once it is done
	// the server is past that request, whether it sent a completion
	// event or (after an error) never will.
	idle  x11.Fence
	surf  *gfx.Surface
	shown uint64 // present count when last shown
}

func newX11(a *App) (*x11Backend, error) {
	c, err := x11.Dial()
	if err != nil {
		return nil, err
	}
	b := &x11Backend{app: a, c: c, scr: c.Screen(), windows: map[uint32]*x11Window{}, cursors: map[Cursor]uint32{}, cursorFontName: "cursor", scale: 1}
	if err := b.init(); err != nil {
		c.Close()
		return nil, err
	}
	return b, nil
}

func (b *x11Backend) init() error {
	c := b.c
	// A depth-24 TrueColor visual with the usual masks, whose pixmaps
	// have 32 bits per pixel, matches the framebuffer's BGRX bytes;
	// prefer the root visual. Depth 32 is not taken: under a compositor
	// it would show the framebuffer's alpha.
	ok := false
	if v, found := b.scr.FindVisual(b.scr.RootVisual); found && x11VisualFits(v) {
		b.visual, ok = v, true
	}
	if !ok {
		for _, v := range b.scr.Visuals {
			if x11VisualFits(v) {
				b.visual, ok = v, true
				break
			}
		}
	}
	if !ok {
		return errors.New("window: X server has no 24-bit TrueColor visual")
	}
	if !x11Has32bpp(c.Setup.Formats, b.visual.Depth) {
		return errors.New("window: X server does not store depth-24 pixels in 32 bits")
	}
	if b.visual.ID != b.scr.RootVisual {
		id, err := c.NewID()
		if err != nil {
			return err
		}
		if err := c.CreateColormap(id, b.scr.Root, b.visual.ID); err != nil {
			return err
		}
		b.cmap = id
	}
	if err := c.EnableBigRequests(); err != nil {
		return err
	}
	if c.Setup.ImageByteOrder == 0 { // MIT-SHM images are sent as they are
		b.shm = c.NewShm()
	}
	if os.Getenv("RADUI_X11_NOSHM") != "" {
		b.shm = nil
	}
	if b.shm != nil {
		b.shmDone = b.shm.CompletionCode()
	}
	as, err := c.InternAtoms("WM_PROTOCOLS", "WM_DELETE_WINDOW", "_NET_WM_PING", "_NET_WM_NAME", "UTF8_STRING",
		"_NET_WM_STATE", "_NET_WM_STATE_MAXIMIZED_HORZ", "_NET_WM_STATE_MAXIMIZED_VERT", "_NET_WM_STATE_FULLSCREEN",
		"_NET_WM_STATE_HIDDEN", "WM_CHANGE_STATE", "_NET_WM_PID", "_NET_ACTIVE_WINDOW", "_NET_WM_STATE_ABOVE",
		"_NET_WM_STATE_DEMANDS_ATTENTION")
	if err != nil {
		return err
	}
	b.atoms = x11Atoms{as[0], as[1], as[2], as[3], as[4], as[5], as[6], as[7], as[8], as[9], as[10], as[11], as[12], as[13], as[14]}
	b.detectable = c.EnableDetectableAutoRepeat()
	if err := c.SelectXKBMapEvents(); err != nil {
		return err
	}
	if err := b.loadKeymap(); err != nil {
		return err
	}
	if t, err := compose.Load(); err == nil {
		b.compose = t.NewState()
	}
	// Xft.dpi lives on the root window; watch it for changes, and the
	// root's size and RRSetMonitor (a root ConfigureNotify) for the
	// monitors.
	const rootMask = x11.PropertyChangeMask | x11.StructureNotifyMask
	if err := c.ChangeWindowAttributes(b.scr.Root, x11.Values{{Bit: x11.CWEventMask, Val: rootMask}}); err != nil {
		return err
	}
	b.scale = b.readScale()
	b.initRandR()
	b.initXI()
	if sel, err := x11.NewSelections(c); err == nil {
		// A transfer to the root window must not touch the mask above.
		sel.Watch(b.scr.Root, rootMask)
		sel.Pump = b.pumpWaiting
		b.sel = sel
	}
	b.initDnd()
	return c.Sync()
}

func x11VisualFits(v x11.Visual) bool {
	return v.Class == 4 && v.Depth == 24 &&
		v.RedMask == 0xff0000 && v.GreenMask == 0xff00 && v.BlueMask == 0xff
}

// x11Has32bpp reports whether pixmaps of that depth use 32 bits per
// pixel, as the framebuffer does.
func x11Has32bpp(fs []x11.Format, depth uint8) bool {
	for _, f := range fs {
		if f.Depth == depth {
			return f.BitsPerPixel == 32
		}
	}
	return false
}

// readScale returns the scale the Xft.dpi resource asks for, or 1.
func (b *x11Backend) readScale() float64 {
	p, err := b.c.GetProperty(b.scr.Root, x11.AtomResourceManager, 1<<20)
	if err != nil || p.Format != 8 {
		return 1
	}
	return x11ScaleFromResources(string(p.Value))
}

func (b *x11Backend) loadKeymap() error {
	km, err := b.c.GetKeyboardMapping()
	if err != nil {
		return err
	}
	mm, err := b.c.GetModifierMapping()
	if err != nil {
		return err
	}
	b.keys = newX11Keymap(km.MinKeycode, km.PerCode, km.Syms, mm)
	// Without XKB, or with a reply that cannot be read, the core mapping
	// is all there is.
	b.keys.xmap, _ = b.c.GetXKBMap()
	return nil
}

func (b *x11Backend) wait(timeout time.Duration) error {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	for {
		b.dndIdle()
		b.imeResume()
		t := timeout
		if timeout > 0 {
			t = max(time.Until(deadline), 0)
		}
		if len(b.app.queue) > 0 {
			t = 0 // keys the input method held went local
		}
		if next, ok := b.nextReady(); ok {
			if until := max(time.Until(next), 0); t < 0 || until < t {
				t = until
			}
		}
		if next, ok := b.dndDeadline(); ok {
			if until := max(time.Until(next), 0); t < 0 || until < t {
				t = until
			}
		}
		if err := b.c.Wait(t); err != nil {
			return err
		}
		b.dispatch(b.c.Events())
		b.imePump()
		// After the dispatch: when the wait ran out, the timeout above
		// was 0 and the source's messages queued meanwhile were read.
		b.dropExpired()
		b.pace()
		b.app.takePosted()
		if timeout == 0 || len(b.app.queue) > 0 || b.app.frameDue() || b.app.nothingToWaitFor() {
			return nil
		}
		if timeout > 0 && !time.Now().Before(deadline) {
			return nil
		}
	}
}

// nextReady is the earliest time a presented frame's window becomes ready.
func (b *x11Backend) nextReady() (time.Time, bool) {
	var t time.Time
	ok := false
	for _, ww := range b.windows {
		if ww.frameWait && ww.fenceDone && (!ok || ww.readyAt.Before(t)) {
			t, ok = ww.readyAt, true
		}
	}
	return t, ok
}

// pace marks windows ready for their next frame once the server has
// handled the last one and the frame interval has passed.
func (b *x11Backend) pace() {
	now := time.Now()
	if b.sel != nil {
		b.sel.Expire(now)
	}
	for _, ww := range b.windows {
		if buf := ww.buf; buf != nil && buf.busy && ww.checkIdle() {
			ww.flushExposed()
		}
		if !ww.frameWait {
			continue
		}
		if !ww.fenceDone && b.c.Done(ww.fence) {
			ww.fenceDone = true
			ww.readyAt = max64t(ww.readyAt, now)
		}
		if ww.fenceDone && !now.Before(ww.readyAt) {
			ww.frameWait = false
			ww.w.frameReady = true
		}
	}
}

func max64t(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (b *x11Backend) wake() { b.c.Wake() }

func (b *x11Backend) close() {
	b.imeClose()
	b.closePointerLock()
	for _, cur := range b.cursors {
		b.c.FreeCursor(cur)
	}
	if b.cursorFont != 0 {
		b.c.CloseFont(b.cursorFont)
	}
	if b.sel != nil {
		b.sel.Close()
	}
	b.c.Sync()
	b.c.Close()
}

// selections returns b.sel as an x11Selection, or nil without one.
func (b *x11Backend) selections() x11Selection {
	if b.sel == nil {
		return nil
	}
	return b.sel
}

// setClipboard takes the clipboard or the primary selection; like the
// Wayland backend, it keeps the text inside the app when it can't.
func (b *x11Backend) setClipboard(primary bool, text string) {
	if !primary {
		b.richClip = nil
	}
	b.clip.set(b.selections(), primary, text)
}

// clipboard returns the app's own text, or reads another app's.
func (b *x11Backend) clipboard(primary bool) (string, bool) {
	return b.clip.get(b.selections(), primary)
}

// x11Selection is the part of *x11.Selections the clipboard uses.
type x11Selection interface {
	Set(primary bool, text string) error
	Get(primary bool) (string, error)
	Owner(primary bool) (uint32, error)
	Window() uint32
}

// x11Clip keeps the clipboard (index 0) and primary selection (1) text
// inside the app when this client could not take the selection.
type x11Clip struct {
	text [2]string
	has  [2]bool
	// owner is the selection's owner when the app fell back to keeping
	// text itself (0, or our own selection window); another owner
	// since then makes it stale.
	owner [2]uint32
}

func (c *x11Clip) set(sel x11Selection, primary bool, text string) {
	i := 0
	if primary {
		i = 1
	}
	c.text[i], c.has[i], c.owner[i] = "", false, 0
	if sel != nil {
		if sel.Set(primary, text) == nil {
			return
		}
		// Set failed. With another client owning the selection, the
		// user's copy goes nowhere: reading the clipboard reads that
		// owner, as every other app does. Keep the text only when
		// nobody else owns it (or the owner can't be asked).
		owner, err := sel.Owner(primary)
		if err == nil && owner != 0 && owner != sel.Window() {
			return
		}
		if err == nil {
			c.owner[i] = owner
		}
	}
	c.text[i], c.has[i] = text, true
}

// get returns the app's own text, or reads another app's. Reading
// blocks the caller (x11.Selections.Get): at most Selections.Limit
// (10 s) in all, reached only by an owner that keeps answering, and
// Selections.Timeout (2 s) after the owner's last answer, so an owner
// that never answers costs 2 s. Meanwhile the backend keeps answering
// _NET_WM_PING, repainting exposed areas from the last frame and
// serving other clients' selection requests (pumpWaiting); input and
// other events wait for the next Poll.
func (c *x11Clip) get(sel x11Selection, primary bool) (string, bool) {
	if text, ok := c.kept(sel, primary); ok || sel == nil {
		return text, ok
	}
	text, err := sel.Get(primary)
	return text, err == nil
}

// kept returns the text kept in the app, forgetting it once another
// client has taken the selection.
func (c *x11Clip) kept(sel x11Selection, primary bool) (string, bool) {
	i := 0
	if primary {
		i = 1
	}
	if sel != nil && c.has[i] {
		// The text kept in the app holds until another client takes
		// the selection. Our own selection window counts as no other
		// client: when the owner query failed in set, c.owner is 0 even
		// though we may still own the selection with older text.
		if owner, err := sel.Owner(primary); err == nil && owner != c.owner[i] && owner != sel.Window() {
			c.text[i], c.has[i] = "", false
		}
	}
	return c.text[i], c.has[i]
}

// --- windows ---

func (b *x11Backend) newWindow(w *Window, o Options) (windowBackend, error) {
	c := b.c
	id, err := c.NewID()
	if err != nil {
		return nil, err
	}
	gc, err := c.NewID()
	if err != nil {
		return nil, err
	}
	w.scale = b.scale
	ww := &x11Window{b: b, w: w, id: id, gc: gc, depth: b.visual.Depth,
		minW: o.MinWidth, minH: o.MinHeight, maxW: o.MaxWidth, maxH: o.MaxHeight}
	ww.pxW, ww.pxH = w.FramebufferSize()
	vals := x11.Values{
		{Bit: x11.CWBackPixel, Val: 0xffffff},
		{Bit: x11.CWBorderPixel, Val: 0},
		{Bit: x11.CWBitGravity, Val: 1}, // NorthWest: keep the pixels on resize
		{Bit: x11.CWEventMask, Val: x11.KeyPressMask | x11.KeyReleaseMask | x11.ButtonPressMask |
			x11.ButtonReleaseMask | x11.EnterWindowMask | x11.LeaveWindowMask | x11.PointerMotionMask |
			x11.ExposureMask | x11.StructureNotifyMask | x11.FocusChangeMask | x11.PropertyChangeMask |
			x11.KeymapStateMask},
	}
	if b.cmap != 0 {
		vals = append(vals, struct{ Bit, Val uint32 }{x11.CWColormap, b.cmap})
	}
	var x0, y0 int
	switch {
	case o.Positioned: // toolwindow.go
		x0 = clampCoord(int(math.Round(float64(o.ScreenX) * w.scale)))
		y0 = clampCoord(int(math.Round(float64(o.ScreenY) * w.scale)))
		ww.usPos, ww.usX, ww.usY = true, x0, y0
	case o.Owner != nil && !o.ToolWindow:
		x0, y0, _ = b.ownedOrigin(o.Owner, ww.pxW, ww.pxH)
	}
	if err := c.CreateWindow(id, b.scr.Root, int16(x0), int16(y0), uint16(clampPx(ww.pxW)), uint16(clampPx(ww.pxH)),
		b.visual.Depth, b.visual.ID, vals); err != nil {
		return nil, err
	}
	if err := c.CreateGC(gc, id); err != nil {
		return nil, err
	}
	b.selectXI(id)
	b.dndAware(id)
	ww.setTitle(o.Title)
	class := o.AppID
	if class == "" {
		class = filepath.Base(os.Args[0])
	}
	c.ChangeProperty(id, x11.AtomWMClass, x11.AtomString, 8, []byte(class+"\x00"+class+"\x00"))
	c.ChangeProperty32(id, b.atoms.wmProtocols, x11.AtomAtom, b.atoms.wmDeleteWindow, b.atoms.netWMPing)
	c.ChangeProperty32(id, b.atoms.netWMPid, x11.AtomCardinal, uint32(os.Getpid()))
	if h, err := os.Hostname(); err == nil {
		c.ChangeProperty(id, x11.AtomWMClientMachine, x11.AtomString, 8, []byte(h))
	}
	ww.sendSizeHints()
	if w.customTitle || w.undecorated {
		ww.setDecorations(false)
	}
	if o.Owner != nil {
		ww.setOwned(o.Owner, w.modal, w.tool)
	}
	if o.Maximized {
		ww.startMaximized()
	}
	if err := c.MapWindow(id); err != nil {
		return nil, err
	}
	// USPosition is for the first map only: later hints (SetMinSize)
	// must not move the window back.
	ww.usPos = false
	if err := c.Sync(); err != nil {
		return nil, err
	}
	b.windows[id] = ww
	ww.findMonitor()
	w.wantFrame()
	fw, fh := w.FramebufferSize()
	b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
	return ww, nil
}

func clampPx(v int) int { return min(max(v, 1), 32767) }

// sendSizeHints sets WM_NORMAL_HINTS from the logical limits.
func (ww *x11Window) sendSizeHints() {
	var h [18]uint32
	s := ww.w.scale
	if ww.usPos {
		h[0] |= 1 // USPosition: the frame's top left, from Options.Positioned
		h[1], h[2] = uint32(int32(ww.usX)), uint32(int32(ww.usY))
	}
	if ww.minW > 0 || ww.minH > 0 {
		h[0] |= 16 // PMinSize
		h[5], h[6] = uint32(scaled(max(ww.minW, 1), s)), uint32(scaled(max(ww.minH, 1), s))
	}
	if ww.maxW > 0 || ww.maxH > 0 {
		h[0] |= 32 // PMaxSize
		mw, mh := 32767, 32767
		if ww.maxW > 0 {
			mw = scaled(ww.maxW, s)
		}
		if ww.maxH > 0 {
			mh = scaled(ww.maxH, s)
		}
		h[7], h[8] = uint32(mw), uint32(mh)
	}
	ww.b.c.ChangeProperty32(ww.id, x11.AtomWMNormalHints, x11.AtomWMSizeHints, h[:]...)
}

func (ww *x11Window) setTitle(t string) {
	c := ww.b.c
	c.ChangeProperty(ww.id, ww.b.atoms.netWMName, ww.b.atoms.utf8String, 8, []byte(t))
	c.ChangeProperty(ww.id, x11.AtomWMName, x11.AtomString, 8, latin1(t))
}

// latin1 converts to ISO 8859-1, the encoding of STRING properties.
func latin1(s string) []byte {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			r = '?'
		}
		b = append(b, byte(r))
	}
	return b
}

func (ww *x11Window) sendState(on bool, a1, a2 uint32) {
	b := ww.b
	if ww.withdrawn {
		ww.keepState(on, a1, a2) // the window manager ignores a withdrawn window
		return
	}
	action := uint32(0)
	if on {
		action = 1
	}
	ev := x11.ClientMessage(ww.id, b.atoms.netWMState, action, a1, a2, 1)
	b.c.SendEvent(false, b.scr.Root, x11.SubstructureNotify|x11.SubstructureRedirect, ev)
}

func (ww *x11Window) setMaximized(on bool) {
	ww.sendState(on, ww.b.atoms.netWMStateMaxH, ww.b.atoms.netWMStateMaxV)
}

// startMaximized puts the maximized states into _NET_WM_STATE before the
// window is first mapped (EWMH), beside those that setOwned set.
func (ww *x11Window) startMaximized() {
	at := ww.b.atoms
	ww.b.c.ChangeProperty32(ww.id, at.netWMState, x11.AtomAtom, ww.keepModal([]uint32{at.netWMStateMaxH, at.netWMStateMaxV})...)
}

func (ww *x11Window) setFullscreen(on bool) {
	ww.sendState(on, ww.b.atoms.netWMStateFullscreen, 0)
}

func (ww *x11Window) minimize() {
	b := ww.b
	ev := x11.ClientMessage(ww.id, b.atoms.wmChangeState, 3) // IconicState
	b.c.SendEvent(false, b.scr.Root, x11.SubstructureNotify|x11.SubstructureRedirect, ev)
}

func (ww *x11Window) readState() {
	b := ww.b
	p, err := b.c.GetProperty(ww.id, b.atoms.netWMState, 4096)
	if err != nil {
		return
	}
	var mh, mv bool
	ww.fullscr, ww.hidden = false, false
	for _, a := range p.Uint32s() {
		switch a {
		case b.atoms.netWMStateMaxH:
			mh = true
		case b.atoms.netWMStateMaxV:
			mv = true
		case b.atoms.netWMStateFullscreen:
			ww.fullscr = true
		case b.atoms.netWMStateHidden:
			ww.hidden = true
		}
	}
	ww.maximized = mh && mv
	ww.w.setState(WindowState{Maximized: ww.maximized, Fullscreen: ww.fullscr})
	ww.w.setSuspended(ww.hidden)
}

func (ww *x11Window) framebuffer() (*gfx.Surface, error) {
	fw, fh := ww.w.FramebufferSize()
	fw, fh = max(fw, 1), max(fh, 1)
	if ww.buf != nil && (ww.buf.w != fw || ww.buf.h != fh) {
		if err := ww.waitIdle(); err != nil {
			return nil, err
		}
		ww.freeBuffer()
	}
	if ww.buf == nil {
		buf, err := ww.b.newBuffer(fw, fh)
		if err != nil {
			return nil, err
		}
		ww.buf = buf
	}
	// The server may still be reading the last frame from shared memory.
	if err := ww.waitIdle(); err != nil {
		return nil, err
	}
	ww.age = 0
	if ww.buf.shown != 0 {
		ww.age = int(ww.presents + 1 - ww.buf.shown)
	}
	ww.drawing = true
	ww.buf.surf.ResetState()
	return ww.buf.surf, nil
}

// waitIdle waits until the server has read the shared buffer.
func (ww *x11Window) waitIdle() error {
	for !ww.checkIdle() {
		if err := ww.b.c.Wait(time.Second); err != nil {
			return err
		}
		ww.b.dispatch(ww.b.c.Events())
	}
	return nil
}

// checkIdle clears busy once the server is past the last put, and
// reports whether the buffer is idle.
//
// A put the server refused sends an error and no completion event, so
// its pixels never reached the window and the next present must send
// the whole buffer (#73). The completion event comes before the fence's
// reply, so once the fence is done the event, if any, has been read; it
// may still be queued, though, so queued events are dispatched first
// (#58 N1), and only a put still busy after that counts as failed.
func (ww *x11Window) checkIdle() bool {
	buf := ww.buf
	if buf == nil || !buf.busy {
		return true
	}
	c := ww.b.c
	if !c.Done(buf.idle) {
		return false
	}
	put := buf.putSeq
	if c.Pending() {
		ww.b.dispatch(c.Events())
	}
	if buf.busy && buf.putSeq != put {
		// The completion event let flushExposed put lost areas back: the
		// server may be reading the buffer again.
		return false
	}
	if buf.busy {
		buf.busy = false
		if ww.buf == buf {
			ww.full = true
		}
	}
	return true
}

// setIdle marks the buffer idle on its completion event.
func (buf *x11Buffer) setIdle(c *x11.Conn) {
	if buf.busy {
		c.Forget(buf.idle)
		buf.busy = false
	}
}

func (b *x11Backend) newBuffer(w, h int) (*x11Buffer, error) {
	n := int64(w) * int64(h) * 4 // the sides follow X11's 16-bit window sizes, so int64 cannot wrap
	if w <= 0 || h <= 0 || n > math.MaxInt {
		// On 386 a 32767 by 32767 buffer wrapped int (#330).
		return nil, fmt.Errorf("window: a %dx%d framebuffer is too big", w, h)
	}
	size := int(n)
	buf := &x11Buffer{w: w, h: h}
	if b.shm != nil {
		f, err := memfd.Create("radui-x11", size)
		if err == nil {
			seg, err2 := b.c.NewID()
			if err2 == nil {
				err2 = b.shm.AttachFd(seg, f.FD)
			}
			if err2 == nil {
				// The server has its own mapping now; keep ours and
				// close the descriptor, to hold one fd less per window.
				buf.shared, buf.seg, buf.data, buf.shm = true, seg, f.Data, b.shm
				syscall.Close(f.FD)
			} else {
				f.Close()
				b.shm = nil // fall back to PutImage from now on
			}
		}
	}
	if buf.data == nil {
		buf.data = make([]byte, size)
	}
	buf.surf = gfx.NewSurfaceFrom(buf.data, w, h, w*4)
	return buf, nil
}

func (ww *x11Window) freeBuffer() {
	if ww.buf == nil {
		return
	}
	ww.buf.setIdle(ww.b.c)
	// A caller may still hold the Surface from before a resize or Close.
	emptySurface(ww.buf.surf)
	if ww.buf.shared {
		ww.buf.shm.Detach(ww.buf.seg)
		syscall.Munmap(ww.buf.data)
	}
	ww.buf = nil
}

func (ww *x11Window) framebufferAge() int {
	if !ww.drawing {
		return 0
	}
	return ww.age
}

func (ww *x11Window) previousFrame() *gfx.Surface {
	if ww.buf == nil || ww.presents == 0 || ww.buf.shown != ww.presents {
		return nil
	}
	fw, fh := ww.w.FramebufferSize()
	if ww.buf.w != max(fw, 1) || ww.buf.h != max(fh, 1) {
		return nil
	}
	return ww.buf.surf
}

// present copies the damaged parts of the framebuffer to the window.
func (ww *x11Window) present(damage []gfx.Rect) error {
	if _, err := ww.framebuffer(); err != nil {
		return err
	}
	ww.drawing = false
	buf := ww.buf
	if ww.full || buf.shown == 0 { // a new buffer has never been sent
		damage, ww.full = nil, false
	}
	var rs []x11Rect
	if damage == nil {
		rs = []x11Rect{{0, 0, buf.w, buf.h}}
	} else {
		rs = append(x11DamageRects(damage, ww.w.scale, buf.w, buf.h), ww.exposed...)
	}
	ww.exposed = nil
	if err := ww.put(rs); err != nil {
		return err
	}
	ww.presents++
	buf.shown = ww.presents
	// After a ShmPutImage the buffer's idle fence also tells when the
	// server has handled the frame; core PutImage needs its own.
	f := buf.idle
	if !buf.shared || !buf.busy {
		var err error
		if f, err = ww.b.c.NewFence(); err != nil {
			return err
		}
	}
	if ww.frameWait && !ww.fenceDone {
		// A frame presented before the last one was paced: nobody asks
		// about that one's fence any more.
		ww.b.c.Forget(ww.fence)
	}
	ww.fence, ww.fenceDone, ww.frameWait = f, false, true
	ww.beat = nextBeat(ww.beat, time.Now(), ww.frameInterval())
	ww.readyAt = ww.beat
	return ww.b.c.Flush()
}

// nextBeat returns when to draw the frame after one presented at now. last is
// what it returned for the frame before. While frames follow each other they
// keep an even beat, however long each takes to draw: with the drawing added to
// the interval, a film as fast as the monitor would lose pictures.
func nextBeat(last, now time.Time, interval time.Duration) time.Time {
	late := now.Sub(last)
	if late < 0 || late >= 2*interval {
		return now.Add(interval) // the first one, or the first after a rest
	}
	return last.Add((late/interval + 1) * interval)
}

type x11Rect struct{ x, y, w, h int }

// x11DamageRects converts logical damage rectangles to device pixels,
// rounded outwards and clipped to the buffer.
func x11DamageRects(damage []gfx.Rect, s float64, bw, bh int) []x11Rect {
	var out []x11Rect
	for _, d := range damage {
		x0 := max(0, int(math.Floor(d.X*s)))
		y0 := max(0, int(math.Floor(d.Y*s)))
		x1 := min(bw, int(math.Ceil((d.X+d.W)*s)))
		y1 := min(bh, int(math.Ceil((d.Y+d.H)*s)))
		if x1 > x0 && y1 > y0 {
			out = append(out, x11Rect{x0, y0, x1 - x0, y1 - y0})
		}
	}
	return out
}

// put sends rectangles of the buffer to the window.
func (ww *x11Window) put(rs []x11Rect) error {
	b, buf := ww.b, ww.buf
	depth := ww.depth
	// The window shows the buffer from (ox, oy) on: a popup without an
	// alpha visual leaves its margin out.
	ox, oy, x1max, y1max := 0, 0, buf.w, buf.h
	if p := ww.pop; p != nil {
		ox, oy = p.offX, p.offY
		x1max, y1max = min(buf.w, ox+p.winW), min(buf.h, oy+p.winH)
	}
	clipped := rs[:0:0]
	for _, r := range rs {
		x0, y0 := max(r.x, ox), max(r.y, oy)
		x1, y1 := min(r.x+r.w, x1max), min(r.y+r.h, y1max)
		if x1 > x0 && y1 > y0 {
			clipped = append(clipped, x11Rect{x0, y0, x1 - x0, y1 - y0})
		}
	}
	rs = clipped
	if buf.shared {
		for i, r := range rs {
			last := i == len(rs)-1
			seq, err := buf.shm.PutImage(ww.id, ww.gc, uint16(buf.w), uint16(buf.h), uint16(r.x), uint16(r.y),
				uint16(r.w), uint16(r.h), int16(r.x-ox), int16(r.y-oy), depth, buf.seg, 0, last)
			if err != nil {
				return err
			}
			if last {
				f, err := b.c.NewFence()
				if err != nil {
					return err
				}
				buf.busy, buf.idle, buf.putSeq = true, f, seq
			}
		}
		return nil
	}
	swap := b.c.Setup.ImageByteOrder != 0
	for _, r := range rs {
		rows := b.c.PutImageRows(r.w)
		if rows <= 0 {
			return fmt.Errorf("window: X server request limit too small for a %d pixel row", r.w)
		}
		for y := r.y; y < r.y+r.h; y += rows {
			n := min(rows, r.y+r.h-y)
			fill := func(dst []byte) { x11Rows(dst, buf.data, buf.w*4, r.x, y, r.w, n, swap) }
			if err := b.c.PutImageFunc(ww.id, ww.gc, uint16(r.w), uint16(n), int16(r.x-ox), int16(y-oy), depth, r.w*n*4, fill); err != nil {
				return err
			}
		}
	}
	return nil
}

// x11Rows copies a w by h rectangle at (x, y) out of pixels with the
// given stride into dst, swapping each pixel's bytes for an MSBFirst
// server.
func x11Rows(dst, pix []byte, stride, x, y, w, h int, swap bool) {
	o := 0
	for row := y; row < y+h; row++ {
		s := row*stride + x*4
		o += copy(dst[o:], pix[s:s+w*4])
	}
	if swap {
		for i := 0; i+3 < o; i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = dst[i+3], dst[i+2], dst[i+1], dst[i]
		}
	}
}

// expose repaints part of the window that the server lost. The last
// frame is put back from the buffer when it is still there and the server
// is done with it; otherwise the area waits for that, or for the next
// present, which then sends it too.
func (ww *x11Window) expose(r x11Rect) {
	if ww.buf == nil || ww.presents == 0 {
		ww.full = true
		ww.w.wantFrame()
		return
	}
	ww.exposed = append(ww.exposed, r)
	ww.flushExposed()
}

func (ww *x11Window) flushExposed() {
	buf := ww.buf
	if len(ww.exposed) == 0 || ww.drawing || buf == nil || buf.busy || buf.shown != ww.presents {
		return
	}
	rs := ww.exposed
	ww.exposed = nil
	ww.put(rs)
}

func (ww *x11Window) setCursor(c Cursor) {
	ww.cursor = c
	ww.b.applyCursor(ww)
}

// The glyphs of the core "cursor" font for each Cursor: the XC_ names
// of X11/cursorfont.h are in x11cursor_linux_test.go. CursorNotAllowed is
// XC_circle, the font having no crossed circle. A shape with no glyph (0)
// shows its fallback's. Cursor themes (Xcursor) are issue #35.
var x11CursorGlyphs = [...]uint16{
	CursorDefault: 68, CursorText: 152, CursorPointer: 60, CursorCrosshair: 34,
	CursorMove: 52, CursorWait: 150, CursorNotAllowed: 24, CursorResizeEW: 108,
	CursorResizeNS: 116, CursorResizeNESW: 12, CursorResizeNWSE: 14,
	CursorHelp: 92, CursorCell: 90, CursorGrab: 58,
	CursorResizeN: 138, CursorResizeE: 96, CursorResizeS: 16, CursorResizeW: 70,
	CursorResizeNE: 136, CursorResizeNW: 134, CursorResizeSE: 14, CursorResizeSW: 12,
}

// x11Glyph is the cursor font glyph that shows c.
func x11Glyph(c Cursor) uint16 {
	return x11CursorGlyphs[resolveCursor(c, func(c Cursor) bool {
		return int(c) < len(x11CursorGlyphs) && x11CursorGlyphs[c] != 0
	})]
}

func (b *x11Backend) applyCursor(ww *x11Window) {
	c := ww.cursor
	if rc, ok := ww.titleBarCursor(); ok {
		c = rc // the custom title bar's resize band
	}
	if b.plock.ww == ww {
		c = CursorHidden // the pointer lock wins over the title bar
	}
	var cur uint32
	if c.isCustom() {
		if cur = b.customCursor(c); cur == 0 {
			c = CursorDefault // released, or no RENDER
		}
	}
	if cur == 0 {
		var ok bool
		if cur, ok = b.cursors[c]; !ok {
			cur = b.makeCursor(c)
			b.cursors[c] = cur
		}
	}
	b.c.ChangeWindowAttributes(ww.id, x11.Values{{Bit: x11.CWCursor, Val: cur}})
}

// makeCursor makes a cursor from the core cursor font, or an empty one
// for CursorHidden. 0 (the parent's cursor) is the fallback.
func (b *x11Backend) makeCursor(c Cursor) uint32 {
	if c == CursorHidden {
		id, err := b.c.NewID()
		if err != nil {
			return 0
		}
		pix, err1 := b.c.NewID()
		gc, err2 := b.c.NewID()
		if err1 != nil || err2 != nil {
			return 0
		}
		b.c.CreatePixmap(pix, b.scr.Root, 1, 1, 1)
		b.c.CreateGC(gc, pix)
		b.c.PutImage(pix, gc, 1, 1, 0, 0, 1, make([]byte, 4)) // a cleared bitmap
		b.c.CreateCursor(id, pix, pix)
		b.c.FreeGC(gc)
		b.c.FreePixmap(pix)
		return id
	}
	if b.noCursorFont {
		return 0
	}
	if b.cursorFont == 0 {
		f, err := b.c.NewID()
		if err != nil {
			return 0
		}
		// Without the font (a server with no core fonts) every glyph
		// cursor would be a BadFont error: keep the parent's cursor, and
		// do not ask again.
		if b.c.OpenFont(f, b.cursorFontName) != nil {
			b.noCursorFont = true
			return 0
		}
		b.cursorFont = f
	}
	id, err := b.c.NewID()
	if err != nil {
		return 0
	}
	b.c.CreateGlyphCursor(id, b.cursorFont, x11Glyph(c))
	return id
}

func (ww *x11Window) pending() bool { return ww.frameWait }

// exportHandle names the window to the desktop portal.
func (ww *x11Window) exportHandle() string { return "x11:" + strconv.FormatUint(uint64(ww.id), 16) }

func (ww *x11Window) native() uintptr { return uintptr(ww.id) }

func (ww *x11Window) close() {
	b := ww.b
	if b.kbFocus == ww {
		b.kbFocus, b.keysDown = nil, b.keysDown[:0]
	}
	if b.ptrFocus == ww {
		b.ptrFocus = nil
	}
	if ww.pop != nil {
		ww.closePopup()
	}
	b.endHeldGrab(ww)
	b.dropLock(ww)
	if ww.frameWait && !ww.fenceDone {
		b.c.Forget(ww.fence)
	}
	ww.freeBuffer()
	b.c.FreeGC(ww.gc)
	b.c.DestroyWindow(ww.id)
	delete(b.windows, ww.id)
	b.dndClosed(ww)
	b.imeClosed(ww)
	b.c.Sync()
}

// --- events ---

func (b *x11Backend) dispatch(evs [][]byte) {
	defer b.updateMonitors()
	defer b.dragUpdate() // once per batch, for the latest pointer position
	for i := 0; i < len(evs); i++ {
		ev := evs[i]
		code := x11.Code(ev)
		b.plock.seq = b.c.EventSeq(ev)
		if b.sel != nil && b.sel.Handle(ev) {
			continue
		}
		if b.shmDone != 0 && code == b.shmDone {
			b.shmCompletion(ev)
			continue
		}
		if code == x11.EvKeymapNotify { // it has no window field
			b.escKeymap(x11.DecodeKeymap(ev))
			continue
		}
		if code == x11.EvMappingNotify {
			if ev[4] != 2 { // keyboard or modifier mapping, not the pointer's
				b.loadKeymap()
			}
			continue
		}
		if b.c.IsXKBMapEvent(ev) {
			// A new layout sends several: read the map once for a run.
			if i+1 == len(evs) || !b.c.IsXKBMapEvent(evs[i+1]) {
				b.loadKeymap()
			}
			continue
		}
		if code == x11.EvPropertyNotify {
			pe := x11.DecodeProperty(ev)
			if pe.Window == b.scr.Root && pe.Atom == x11.AtomResourceManager {
				b.setScale(b.readScale())
				continue
			}
		}
		if b.xiEvent(ev) || b.monitorEvent(ev) || b.dndMessage(ev) {
			continue
		}
		ww := b.windows[x11.EventWindow(ev)]
		if ww == nil {
			continue
		}
		if code >= x11.EvButtonPress && code <= x11.EvLeaveNotify {
			ie := x11.DecodeInput(ev)
			if b.dndPointer(ww, code, ie) || b.skipPointer(ww, code, ie) {
				continue
			}
		}
		switch code {
		case x11.EvKeyPress, x11.EvKeyRelease:
			ie := x11.DecodeInput(ev)
			b.state = ie.State
			pressed := code == x11.EvKeyPress
			if pressed {
				b.userTime = ie.Time
			}
			repeat := false
			if !pressed && !b.detectable && i+1 < len(evs) && x11.Code(evs[i+1]) == x11.EvKeyPress {
				// Without XKB's detectable auto-repeat, a repeat comes as a
				// release and a press with the same time stamp. Only a pair
				// in the same batch from Events is recognised; split across
				// two reads it is reported as a real release and press.
				// Every XKB server (Xorg, Xwayland, Xvfb) grants detectable
				// auto-repeat, so this path is a fallback only.
				next := x11.DecodeInput(evs[i+1])
				if next.Detail == ie.Detail && next.Time == ie.Time {
					i++
					pressed, repeat = true, true
				}
			}
			b.key(ww, ie.Detail, ie.State, pressed, repeat)
		case x11.EvButtonPress, x11.EvButtonRelease:
			ie := x11.DecodeInput(ev)
			b.state = ie.State
			ww.button(ie, code == x11.EvButtonPress)
		case x11.EvMotionNotify:
			ie := x11.DecodeInput(ev)
			b.state = ie.State
			ww.motion(ie)
		case x11.EvEnterNotify:
			if b.plock.ww == ww {
				continue // the hidden pointer crossing the edge before a warp
			}
			ie := x11.DecodeInput(ev)
			b.state = ie.State
			ww.inside = true
			b.ptrFocus = ww
			b.applyCursor(ww)
			// The pointer was elsewhere, or another client's grab (a
			// menu of another app) had its events: the scroll valuators
			// moved without us. Whatever the mode, since the app's own
			// grab transitions were dropped by skipPointer above.
			b.xiBaselines()
			x, y := ww.pos(ie)
			b.app.push(PointerEvent{ww.w, PointerEnter, x, y, b.keys.mods(ie.State)})
		case x11.EvLeaveNotify:
			if b.plock.ww == ww {
				continue
			}
			ie := x11.DecodeInput(ev)
			ww.inside = false
			x, y := ww.pos(ie)
			mods := b.keys.mods(ie.State)
			if ie.Mode == 1 { // another client grabbed the pointer: end the drag
				ww.releaseHeld(x, y, mods)
			}
			if len(ww.held) == 0 {
				b.app.push(PointerEvent{ww.w, PointerLeave, x, y, mods})
				if b.ptrFocus == ww {
					b.ptrFocus = nil
				}
			}
		case x11.EvUnmapNotify:
			b.dndUnmapped(ww)
			ww.unmapped()
		case x11.EvFocusIn:
			fe := x11.DecodeFocus(ev)
			if fe.Mode == 1 || fe.Mode == 2 || fe.Detail > 4 { // grabs, pointer and none details
				continue
			}
			if ww.urgent { // ICCCM: the client clears its UrgencyHint
				ww.setUrgencyHint(false)
			}
			if b.kbFocus != ww {
				b.kbFocus = ww
				ww.w.focused = true
				b.app.push(FocusEvent{ww.w, true})
				b.imeFocusIn(ww) // the context follows the focus back
			}
		case x11.EvFocusOut:
			fe := x11.DecodeFocus(ev)
			if fe.Mode == 1 || fe.Mode == 2 || fe.Detail > 4 {
				continue
			}
			if b.kbFocus == ww {
				ww.unlockPointer() // the lock ends with the focus
				b.imeFocusOut(ww)
				n := len(b.app.queue)
				for _, kc := range append([]uint8(nil), b.keysDown...) {
					b.keyLocal(ww, kc, b.state, false, false)
				}
				b.app.loseKeys(n)
				b.keysDown = b.keysDown[:0]
				b.compose.Reset()
				b.kbFocus = nil
				ww.w.focused = false
				b.app.push(FocusEvent{ww.w, false})
				b.dismissGrabbing() // the app lost the keyboard
			}
		case x11.EvExpose:
			ww.exposeEvent(ev)
		case x11.EvConfigureNotify:
			if ww.pop != nil {
				continue // the app sizes its popups
			}
			ce := x11.DecodeConfigure(ev)
			ww.resized(int(ce.W), int(ce.H))
			ww.geomDirty = true
			ww.topMoved()
		case x11.EvPropertyNotify:
			// A withdrawn window's _NET_WM_STATE is deleted by the
			// window manager and set again by Show: no state change.
			if x11.DecodeProperty(ev).Atom == b.atoms.netWMState && !ww.withdrawn {
				ww.readState()
			}
		case x11.EvClientMessage:
			cm := x11.DecodeClientMessage(ev)
			if cm.Type != b.atoms.wmProtocols || cm.Format != 32 {
				continue
			}
			switch cm.Data[0] {
			case b.atoms.wmDeleteWindow:
				b.app.push(CloseEvent{ww.w})
			case b.atoms.netWMPing:
				b.pong(cm)
			}
		}
	}
}

// shmCompletion handles MIT-SHM's completion event: the server is done
// reading a buffer, so exposed areas waiting for it can be put back.
func (b *x11Backend) shmCompletion(ev []byte) {
	sc := x11.DecodeShmCompletion(ev)
	if ww := b.windows[sc.Drawable]; ww != nil && ww.buf != nil && ww.buf.seg == sc.Seg && b.c.EventSeq(ev) == ww.buf.putSeq {
		ww.buf.setIdle(b.c)
		ww.flushExposed()
	}
}

// exposeEvent puts back the area an Expose event names.
func (ww *x11Window) exposeEvent(ev []byte) {
	xe := x11.DecodeExpose(ev)
	r := x11Rect{int(xe.X), int(xe.Y), int(xe.W), int(xe.H)}
	if p := ww.pop; p != nil {
		r.x, r.y = r.x+p.offX, r.y+p.offY
	}
	ww.expose(r)
}

// pong answers the window manager's _NET_WM_PING.
func (b *x11Backend) pong(cm x11.ClientMessageEvent) {
	reply := x11.ClientMessage(b.scr.Root, cm.Type, cm.Data[:]...)
	b.c.SendEvent(false, b.scr.Root, x11.SubstructureNotify|x11.SubstructureRedirect, reply)
}

// pumpWaiting handles, while a clipboard Set or Get or the read of a
// drop waits for another client (x11.Selections.Pump), the events that
// keep the app looking alive and that need nothing from the app: Expose
// (the last frame is put back from the buffer), MIT-SHM completions
// (which let a deferred Expose through) and _NET_WM_PING (without an
// answer the window manager marks the window as not responding). It
// reports whether it took ev.
//
// It runs on the app's goroutine, inside App.Clipboard,
// PrimarySelection, SetClipboard or SetPrimarySelection, possibly
// between the app's Framebuffer and Present, and inside dispatch (a
// Poll or Wait) while dropDrop reads a drop's data: it only sends
// requests (no replies are awaited, as Conn.WaitEvent requires), pushes
// no events, runs no app code and never reaches the selections again.
// Everything else (input, ConfigureNotify, focus, properties, RandR)
// stays queued in order and is dispatched by the next Poll, so the
// app's view of its windows does not change under it while it waits.
func (b *x11Backend) pumpWaiting(ev []byte) bool {
	code := x11.Code(ev)
	if b.shmDone != 0 && code == b.shmDone {
		b.shmCompletion(ev)
		return true
	}
	switch code {
	case x11.EvExpose:
		if ww := b.windows[x11.EventWindow(ev)]; ww != nil {
			ww.exposeEvent(ev)
			return true
		}
	case x11.EvClientMessage:
		cm := x11.DecodeClientMessage(ev)
		if b.windows[cm.Window] != nil && cm.Type == b.atoms.wmProtocols && cm.Format == 32 && cm.Data[0] == b.atoms.netWMPing {
			b.pong(cm)
			return true
		}
	}
	return false
}

// resized handles a new window size in device pixels.
func (ww *x11Window) resized(pw, ph int) {
	if pw == ww.pxW && ph == ww.pxH {
		return
	}
	ww.pxW, ww.pxH = pw, ph
	w := ww.w
	nw, nh := logicalSize(pw, w.scale), logicalSize(ph, w.scale)
	if nw != w.width || nh != w.height {
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, nw, nh, fw, fh})
	}
	w.wantFrame()
}

// setScale applies a new Xft.dpi scale to every window; the windows
// keep their pixel size and get a new logical size. Parents go before
// their popups, so each popup is placed against its parent's new size.
func (b *x11Backend) setScale(s float64) {
	if s == b.scale {
		return
	}
	b.scale = s
	wins := make([]*x11Window, 0, len(b.windows))
	for _, ww := range b.windows {
		wins = append(wins, ww)
	}
	x11ParentsFirst(wins)
	for _, ww := range wins {
		w := ww.w
		w.scale = s
		b.app.push(ScaleEvent{w, s})
		if ww.pop != nil {
			ww.reposition(ww.pop.o)
			continue
		}
		w.width, w.height = logicalSize(ww.pxW, s), logicalSize(ww.pxH, s)
		fw, fh := w.FramebufferSize()
		b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
		w.wantFrame()
		ww.sendSizeHints()
	}
}

// x11ParentsFirst sorts windows so that each popup comes after its
// parent: by popup depth (top-levels first), then by id for a stable
// order. Ids rise with creation today, so they would put parents first
// too; depth keeps the order right whatever way ids are given out.
func x11ParentsFirst(wins []*x11Window) {
	depth := func(ww *x11Window) int {
		d := 0
		for ; ww.pop != nil && ww.pop.parent != nil; ww = ww.pop.parent {
			d++
		}
		return d
	}
	slices.SortFunc(wins, func(a, b *x11Window) int {
		if c := cmp.Compare(depth(a), depth(b)); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})
}

func (ww *x11Window) pos(ie x11.InputEvent) (float64, float64) {
	s := ww.w.scale
	x, y := int(ie.X), int(ie.Y)
	if lx, ly, ok := ww.b.lockPos(ww); ok {
		x, y = lx, ly
	}
	if p := ww.pop; p != nil {
		x, y = x+p.offX, y+p.offY
	}
	return float64(x) / s, float64(y) / s
}

func (ww *x11Window) motion(ie x11.InputEvent) {
	if ww.b.lockMotion(ww, ie) {
		return
	}
	x, y := ww.pos(ie)
	ww.titleBarHover(x, y)
	ww.b.app.push(PointerEvent{ww.w, PointerMove, x, y, ww.b.keys.mods(ie.State)})
}

func (ww *x11Window) button(ie x11.InputEvent, pressed bool) {
	b := ww.b
	if pressed && ww.titleBarPress(ie) || !pressed && ww.swallowRelease(ie) {
		return
	}
	if pressed {
		b.userTime = ie.Time
	}
	x, y := ww.pos(ie)
	mods := b.keys.mods(ie.State)
	var btn Button
	switch ie.Detail {
	case 1:
		btn = ButtonLeft
	case 2:
		btn = ButtonMiddle
	case 3:
		btn = ButtonRight
	case 4, 5, 6, 7: // wheel notches come as presses of buttons 4 to 7
		if pressed {
			dx, dy := 0.0, 0.0
			switch ie.Detail {
			case 4:
				dy = -1
			case 5:
				dy = 1
			case 6:
				dx = -1
			case 7:
				dx = 1
			}
			b.app.push(ScrollEvent{Window: ww.w, DX: dx, DY: dy, X: x, Y: y, Mods: mods, Time: b.clock.at(ie.Time)})
		}
		return
	case 8:
		btn = ButtonBack
	case 9:
		btn = ButtonForward
	default:
		btn = ButtonOther
	}
	if pressed {
		ww.held = append(ww.held, btn)
		b.dndPress(ww, ie)
	} else {
		found := false
		for i, h := range ww.held {
			if h == btn {
				ww.held = append(ww.held[:i], ww.held[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			// Its press went to another of the app's windows, which
			// gets the release (a grab moved the pointer to a popup),
			// or it was already released for it.
			b.routeRelease(ww, ie, btn)
			if h := b.heldGrab; h != nil && len(h.held) == 0 {
				b.endHeldGrab(h) // the release after a cancelled drag
			}
			return
		}
	}
	b.app.push(ButtonEvent{ww.w, btn, pressed, x, y, mods})
	if !pressed && len(ww.held) == 0 {
		b.dndUp(ww, ie)
		b.endHeldGrab(ww)
	}
	if !pressed && len(ww.held) == 0 && !ww.inside {
		// The drag ended outside the window.
		b.app.push(PointerEvent{ww.w, PointerLeave, x, y, mods})
		if b.ptrFocus == ww {
			b.ptrFocus = nil
		}
	}
}

// skipPointer handles what a popup grab changes about a pointer event:
// it records the window's root position, ignores the crossing events of
// the app's own grab, and, for events from outside the app's windows
// that the grab sends to the popup, dismisses the grabbing popups on a
// button press and drops motion unless a button held in the popup is
// being dragged. It reports whether the event is done with.
func (b *x11Backend) skipPointer(ww *x11Window, code uint8, ie x11.InputEvent) bool {
	ww.orgX, ww.orgY = int(ie.RootX)-int(ie.X), int(ie.RootY)-int(ie.Y)
	if b.heldGrab != nil && ie.Mode == 1 && (code == x11.EvEnterNotify || code == x11.EvLeaveNotify) {
		return true // holdPointer's grab, for the pointer still where it was
	}
	if b.grabber == nil || !b.ptrGrab {
		return false
	}
	if (code == x11.EvEnterNotify || code == x11.EvLeaveNotify) && ie.Mode != 0 {
		return true // the grab moving the pointer to the popup, or back
	}
	if b.grabber != ww || !ww.outside(ie) {
		return false
	}
	switch code {
	case x11.EvButtonPress:
		if ie.Detail < 4 || ie.Detail > 7 { // not the wheel
			b.dismissGrabbing()
		}
		return true
	case x11.EvMotionNotify, x11.EvEnterNotify, x11.EvLeaveNotify:
		return len(ww.held) == 0
	}
	return false
}

// releaseHeld releases the buttons held in ww whose own releases will not
// come, at (x, y).
func (ww *x11Window) releaseHeld(x, y float64, mods Mods) {
	if len(ww.held) == 0 {
		return
	}
	b := ww.b
	for i := len(ww.held) - 1; i >= 0; i-- {
		b.app.push(ButtonEvent{ww.w, ww.held[i], false, x, y, mods})
	}
	ww.held = ww.held[:0]
	ww.ups.add(b.app, false, x11Release{})
}

// unmapped is for a window that left the screen (minimized, hidden, on
// another workspace). The server ends the grab of a press in it then, and
// sends neither the release nor always a leave.
func (ww *x11Window) unmapped() {
	b := ww.b
	if b.heldGrab == ww {
		b.heldGrab = nil // over with the window
	}
	was := ww.inside || len(ww.held) > 0
	mods := b.keys.mods(b.state)
	ww.releaseHeld(lostPos, lostPos, mods)
	ww.inside = false
	if was {
		b.app.push(PointerEvent{ww.w, PointerLeave, lostPos, lostPos, mods})
	}
	if b.ptrFocus == ww {
		b.ptrFocus = nil
	}
}

// holdPointer keeps the pointer for a window with a button down, now that the
// popup's grab ends that the press came under: it has no grab of its own, and
// its release would go to whatever is under the pointer. It reports whether
// there is such a window.
func (b *x11Backend) holdPointer(closing *x11Window) bool {
	for _, ww := range b.windows {
		if ww != closing && len(ww.held) > 0 && ww.w.Visible() && b.grabPointer(ww.id) {
			b.heldGrab = ww
			return true
		}
	}
	return false
}

// endHeldGrab ends holdPointer's grab for ww.
func (b *x11Backend) endHeldGrab(ww *x11Window) {
	if b.heldGrab == ww {
		b.heldGrab = nil
		b.ungrabPointer()
	}
}

// routeRelease gives a button release to the app's window that holds
// the button, in its coordinates.
func (b *x11Backend) routeRelease(from *x11Window, ie x11.InputEvent, btn Button) {
	for _, ow := range b.windows {
		if ow == from || !slices.Contains(ow.held, btn) {
			continue
		}
		ie.X, ie.Y = int16(int(ie.RootX)-ow.orgX), int16(int(ie.RootY)-ow.orgY)
		ow.button(ie, false)
		return
	}
}

// key reports a key and, for presses, the text it types: through the
// input method when the window's field has one (x11ime_linux.go), else
// at once with keyLocal.
func (b *x11Backend) key(ww *x11Window, kc uint8, state uint16, pressed, repeat bool) {
	if d := b.dnd.out; pressed && d != nil && !d.released && b.keys.base(kc, state) == 0xff1b {
		b.dragCancel() // Escape ends the app's drag; the key is not reported
		b.dnd.escKey = kc
		return
	}
	if d := b.dnd.out; d != nil && !d.released {
		if sym := b.keys.base(kc, state); sym >= 0xffe1 && sym <= 0xffee || sym == 0xfe03 {
			d.moved = true // a modifier: the target asks what is held again
		}
	}
	if kc == b.dnd.escKey && kc != 0 {
		// That Escape's auto-repeat presses and its release are not
		// reported either (the press never got into keysDown, so a
		// repeat would look like a new press).
		if !pressed {
			b.dnd.escKey = 0
		}
		return
	}
	if b.imeKey(ww, kc, state, pressed, repeat) {
		return
	}
	b.keyLocal(ww, kc, state, pressed, repeat)
}

// keyLocal reports a key through the core keymap and Compose: the path
// of every key with no input method, and of keys it does not take.
func (b *x11Backend) keyLocal(ww *x11Window, kc uint8, state uint16, pressed, repeat bool) {
	if !repeat {
		down := false
		for i, k := range b.keysDown {
			if k == kc {
				down = true
				if !pressed {
					b.keysDown = append(b.keysDown[:i], b.keysDown[i+1:]...)
				}
				break
			}
		}
		switch {
		case pressed && down:
			repeat = true // detectable auto-repeat
		case pressed:
			b.keysDown = append(b.keysDown, kc)
		case !down:
			return // pressed before the window had focus
		}
	}
	base := b.keys.base(kc, state)
	mods := b.keys.mods(state)
	var code uint32 // X keycodes are evdev codes plus 8; below 8 is junk
	if kc >= 8 {
		code = uint32(kc) - 8
	}
	b.app.push(KeyEvent{Window: ww.w, Key: b.keys.key(kc, state), Code: code, Pressed: pressed, Repeat: repeat, Mods: mods,
		Layout: b.keys.layout(kc, state, pressed)})
	if !pressed || xkb.IsModifier(base) {
		return
	}
	sym := b.keys.lookup(kc, state)
	// Ctrl, Alt and Super make a shortcut, not text, unless the key types
	// something else without them: the layout then chooses with them.
	if mods&(ModCtrl|ModAlt|ModSuper) != 0 && sym == b.keys.lookup(kc, state&^(x11Control|b.keys.alt|b.keys.super)) {
		return
	}
	text := ""
	if !repeat || !b.compose.Active() {
		switch res, s := b.compose.Feed(sym); res {
		case compose.Composing, compose.Cancelled:
			return
		case compose.Composed:
			text = s
		default:
			if r := xkb.Rune(sym); r != 0 {
				text = string(r)
			}
		}
	}
	if text != "" && printable(text) {
		b.app.push(TextEvent{ww.w, text})
	}
}
