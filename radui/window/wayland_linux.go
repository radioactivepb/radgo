//go:build linux

package window

import (
	"errors"
	"image"
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/memfd"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/render"
	"git.radon.win/radon/radgo/radui/platform/wayland"
	"git.radon.win/radon/radgo/radui/platform/wayland/staging"
	"git.radon.win/radon/radgo/radui/platform/wayland/xkb"
	"git.radon.win/radon/radgo/radui/platform/wayland/xkb/compose"
)

type wlBackend struct {
	deskCorners *wlRadii // desktopCorners

	app     *App
	deco    decoText // title bar font for client-side decorations
	conn    *wayland.Conn
	display *wayland.Display
	reg     *wayland.Registry

	comp       *wayland.Compositor
	shm        *wayland.Shm
	wm         *wayland.WmBase
	seat       *wayland.Seat
	pointer    *wayland.Pointer
	keyboard   *wayland.Keyboard
	fracMgr    *wayland.FractionalScaleManager
	viewporter *wayland.Viewporter
	decoMgr    *wayland.DecorationManager
	cursorMgr  *wayland.CursorShapeManager
	exporter   *wayland.Exporter
	cursorDev  *wayland.CursorShapeDevice
	outputs    map[uint32]*wayland.Output // by object id
	// Monitors (wlmonitor_linux.go): xdg-output for logical geometry
	// (nil without it), each output's xdg_output and registry name by
	// its object id, and whether setup is done (MonitorEvents start then).
	xdgOutMgr  *wayland.XdgOutputManager
	xdgOutputs map[uint32]*wayland.XdgOutput
	outGlobals map[uint32]uint32 // object id by registry name
	ready      bool
	iconMgr    *wayland.ToplevelIconManager // xdg-toplevel-icon-v1, or nil
	activation *wayland.Activation          // xdg-activation-v1, or nil
	dialogMgr  *wayland.WmDialog            // xdg-dialog-v1, or nil
	dataMgr    *wayland.DataDeviceManager
	primaryMgr *wayland.PrimarySelectionManager
	clip       wlClipboard
	ti         *wayland.TextInput
	tiSurface  uint32 // surface the text input entered, 0 if none
	tiEnabled  bool
	serial     uint32 // of the latest input event, for set_selection
	// Grabs (xdg_popup.grab, start_drag) need the serial of a press:
	// Mutter and Weston refuse a release's or an enter's serial and
	// dismiss the popup or ignore the drag (#215).
	pressSerial uint32 // of the latest pointer button press
	pressButton uint32 // which button that was
	grabSerial  uint32 // of the latest button or key press, for popup grabs
	quietSerial uint32 // of the latest press, or release of a key (quietSerials)
	mutter      bool   // the compositor is Mutter

	windows map[uint32]*wlWindow // by wl_surface id

	// Keyboard.
	keymap      *xkb.Keymap
	compose     *compose.State // nil without a Compose table
	xmods       uint32         // real modifiers from wl_keyboard.modifiers
	xgroup      uint32
	kbFocus     *wlWindow
	kbSurface   uint32 // that has the keyboard: kbFocus's, or a popup's with a quiet grab
	kbLeaving   bool   // a leave came that may not concern kbFocus (keysMayStay)
	mods        Mods
	repeatRate  int32
	repeatDelay int32
	repeatCode  uint32
	repeatNext  time.Time
	keysDown    []uint32 // XKB keycodes pressed while focused

	// Pointer.
	ptrFocus    *wlWindow
	ptrX, ptrY  float64
	enterSerial uint32
	scroll      scrollAccum
	finger      wlFinger     // wlscroll_linux.go
	clock       msClock      // of scroll events
	touchIn     wlTouchInput // touch, tablets and gestures (wltouch_linux.go)

	// Fallback cursor when cursor-shape-v1 is missing.
	cursorSurf  *wayland.Surface
	cursorBuf   *shmBuffer
	cursorScale int
	themed      wlThemeState // the XCursor theme's (wlthemecursor_linux.go)

	plock wlLockState // pointer lock and custom cursors (wlpointerlock_linux.go)

	effects wlEffects // blur (wleffects_linux.go)

	layerShell *staging.LayerShell // zwlr_layer_shell_v1, or nil (wllayer_linux.go)

	renderers renderDisplays[render.Display]

	session wlSession // wlsession_linux.go
}

type scrollAccum struct {
	value    [2]float64 // surface units
	steps    [2]float64 // wheel notches, from discrete or value120
	hasSteps [2]bool
	source   uint32
	// hasSource is false in a frame without axis_source, which one that
	// only has stops may be.
	hasSource bool
	any       bool
	stop      [2]bool // axis_stop
	time      uint32  // of the latest axis or axis_stop
}

func newWayland(a *App) (*wlBackend, error) {
	display, err := wayland.Dial()
	if err != nil {
		return nil, err
	}
	b := &wlBackend{
		app: a, display: display, conn: display.Conn(),
		outputs: map[uint32]*wayland.Output{}, windows: map[uint32]*wlWindow{},
		xdgOutputs: map[uint32]*wayland.XdgOutput{}, outGlobals: map[uint32]uint32{},
		repeatRate: 25, repeatDelay: 600,
	}
	if b.reg, err = display.GetRegistry(); err != nil {
		b.conn.Close()
		return nil, err
	}
	if err := b.conn.Roundtrip(); err != nil {
		b.conn.Close()
		return nil, err
	}
	bind := func(iface string, maxVer uint32, p *wayland.Proxy, obj wayland.Object) bool {
		g, ok := b.reg.Find(iface)
		if !ok {
			return false
		}
		return b.reg.Bind(g, maxVer, p, obj) == nil
	}
	_, b.mutter = b.reg.Find("gtk_shell1") // no other compositor has it
	b.comp, b.shm, b.wm = &wayland.Compositor{}, &wayland.Shm{}, &wayland.WmBase{}
	if !bind("wl_compositor", 6, &b.comp.Proxy, b.comp) ||
		!bind("wl_shm", 1, &b.shm.Proxy, b.shm) ||
		!bind("xdg_wm_base", 6, &b.wm.Proxy, b.wm) {
		b.conn.Close()
		return nil, errors.New("window: compositor lacks wl_compositor, wl_shm or xdg_wm_base")
	}
	if fm := (&wayland.FractionalScaleManager{}); bind("wp_fractional_scale_manager_v1", 1, &fm.Proxy, fm) {
		vp := &wayland.Viewporter{}
		if bind("wp_viewporter", 1, &vp.Proxy, vp) {
			b.fracMgr, b.viewporter = fm, vp
		}
	}
	if dm := (&wayland.DecorationManager{}); bind("zxdg_decoration_manager_v1", 1, &dm.Proxy, dm) {
		b.decoMgr = dm
	}
	if cm := (&wayland.CursorShapeManager{}); bind("wp_cursor_shape_manager_v1", 1, &cm.Proxy, cm) {
		b.cursorMgr = cm
	}
	b.bindPointerLock(bind)
	if x := (&wayland.Exporter{}); bind("zxdg_exporter_v2", 1, &x.Proxy, x) {
		b.exporter = x
	}
	if xm := (&wayland.XdgOutputManager{}); bind("zxdg_output_manager_v1", 3, &xm.Proxy, xm) {
		b.xdgOutMgr = xm
	}
	if im := (&wayland.ToplevelIconManager{}); bind("xdg_toplevel_icon_manager_v1", 1, &im.Proxy, im) {
		b.iconMgr = im
	}
	if xa := (&wayland.Activation{}); bind("xdg_activation_v1", 1, &xa.Proxy, xa) {
		b.activation = xa
	}
	if dm := (&wayland.WmDialog{}); bind("xdg_wm_dialog_v1", 1, &dm.Proxy, dm) {
		b.dialogMgr = dm
	}
	if ls := (&staging.LayerShell{}); bind("zwlr_layer_shell_v1", 4, &ls.Proxy, ls) {
		b.layerShell = ls
	}
	for _, g := range sortedGlobals(b.reg.Globals) {
		if g.Interface == "wl_output" {
			b.bindOutput(g)
		}
		b.effectGlobal(g)
	}
	b.reg.OnGlobal = func(g wayland.Global) {
		if g.Interface == "wl_output" {
			b.bindOutput(g)
		}
		b.effectGlobal(g)
	}
	b.reg.OnGlobalRemove = func(name uint32) {
		b.effectRemoved(name)
		b.globalRemoved(name)
	}
	if s := (&wayland.Seat{}); bind("wl_seat", 9, &s.Proxy, s) {
		b.seat = s
		s.OnCapabilities = b.seatCaps
	}
	if dm := (&wayland.DataDeviceManager{}); b.seat != nil && bind("wl_data_device_manager", 3, &dm.Proxy, dm) {
		b.dataMgr = dm
		b.setupDataDevice()
	}
	if tm := (&wayland.TextInputManager{}); b.seat != nil && bind("zwp_text_input_manager_v3", 1, &tm.Proxy, tm) {
		b.setupTextInput(tm)
	}
	if pm := (&wayland.PrimarySelectionManager{}); b.seat != nil && bind("zwp_primary_selection_device_manager_v1", 1, &pm.Proxy, pm) {
		b.primaryMgr = pm
		b.setupPrimary()
	}
	if err := b.conn.Roundtrip(); err != nil {
		b.conn.Close()
		return nil, err
	}
	b.ready = true
	return b, nil
}

func (b *wlBackend) seatCaps(caps uint32) {
	if caps&wayland.SeatPointer != 0 && b.pointer == nil {
		if p, err := b.seat.GetPointer(); err == nil {
			b.pointer = p
			b.setupPointer(p)
			b.pointerAdded(p)
			if b.cursorMgr != nil {
				b.cursorDev, _ = b.cursorMgr.GetPointer(p)
			}
		}
	} else if caps&wayland.SeatPointer == 0 && b.pointer != nil {
		b.pointerRemoved()
		if b.cursorDev != nil {
			b.cursorDev.Destroy()
			b.cursorDev = nil
		}
		b.pointer.Release()
		// The old pointer may never send leave, so do what OnLeave does.
		b.pointerLost()
		b.pointer = nil
	}
	if caps&wayland.SeatKeyboard != 0 && b.keyboard == nil {
		if k, err := b.seat.GetKeyboard(); err == nil {
			b.keyboard = k
			b.setupKeyboard(k)
		}
	} else if caps&wayland.SeatKeyboard == 0 && b.keyboard != nil {
		b.keyboard.Release()
		// The old keyboard may never send leave, so do what OnLeave does.
		b.keyboardLost()
		b.keyboard = nil
	}
	b.touchCaps(caps)
}

func (b *wlBackend) wait(timeout time.Duration) error {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	// What says that a Renderer has a buffer again may have been read
	// already, by a Roundtrip or by another window's BeginFrame: then
	// nothing more will come to end the wait.
	b.pollRender()
	b.dropsDone() // and so may the wake for it
	if len(b.app.queue) > 0 || b.app.frameDue() {
		timeout = 0
	}
	for {
		t := timeout
		if timeout > 0 {
			t = time.Until(deadline)
			if t < 0 {
				t = 0
			}
		}
		if b.repeatCode != 0 {
			if until := time.Until(b.repeatNext); t < 0 || until < t {
				t = max(until, 0)
			}
		}
		if _, err := b.conn.DispatchTimeout(t); err != nil {
			return err
		}
		b.keysLeft()
		b.app.takePosted()
		b.tickRepeat()
		b.pollRender()
		b.dropsDone()
		if timeout == 0 || len(b.app.queue) > 0 || b.app.frameDue() || b.app.nothingToWaitFor() {
			return nil
		}
		if timeout > 0 && !time.Now().Before(deadline) {
			return nil
		}
	}
}

func (b *wlBackend) wake() { b.conn.Wake() }

func (b *wlBackend) close() {
	b.renderers.close()
	b.closeSession()
	b.closeTouch()
	b.closePointerLock()
	b.closeThemeCursor()
	if b.cursorDev != nil {
		b.cursorDev.Destroy()
	}
	if b.cursorBuf != nil {
		b.cursorBuf.destroy()
	}
	if b.cursorSurf != nil {
		b.cursorSurf.Destroy()
	}
	if b.keyboard != nil {
		b.keyboard.Release()
	}
	if b.pointer != nil {
		b.pointer.Release()
	}
	if b.seat != nil {
		b.seat.Release()
	}
	for id, o := range b.outputs {
		if x := b.xdgOutputs[id]; x != nil {
			x.Destroy()
		}
		o.Release()
	}
	if b.xdgOutMgr != nil {
		b.xdgOutMgr.Destroy()
	}
	if b.iconMgr != nil {
		b.iconMgr.Destroy()
	}
	if b.layerShell != nil {
		b.layerShell.Destroy()
	}
	b.conn.Roundtrip()
	b.conn.Close()
}

// --- windows ---

type wlWindow struct {
	b *wlBackend
	w *Window

	surface  *wayland.Surface
	xsurf    *wayland.XdgSurface
	top      *wayland.Toplevel
	layer    wlLayer // with Options.Layer, in place of xsurf and top
	deco     *wayland.ToplevelDecoration
	frac     *wayland.FractionalScale
	viewport *wayland.Viewport

	configured     bool
	pendW, pendH   int
	scale120       uint32 // from fractional-scale, 0 if none
	preferredScale int32  // from wl_surface.preferred_buffer_scale, 0 if none
	entered        map[uint32]bool
	bufferScale    int32 // last scale sent with set_buffer_scale

	buffers   []*shmBuffer
	cur       *shmBuffer
	frameWait bool
	gpu       wlRender     // with a Renderer (wlrender_linux.go)
	effects   wlWinEffects // opaque region and blur (wleffects_linux.go)
	round     wlCorners    // wlcorners_linux.go
	back      wlBack       // what the app draws on with round corners
	cursor    Cursor
	plock     wlWinLock         // the window's pointer lock (wlpointerlock_linux.go)
	exported  *wayland.Exported // xdg-foreign export, made on first use
	// cfgW and cfgH are the size of the last configure applied; sizeSet
	// means SetSize changed the size since (wlmonitor_linux.go).
	cfgW, cfgH int
	sizeSet    bool
	geoms      wlGeoms             // window geometries that a late configure can repeat
	icons      []*wayland.ShmImage // buffers of the icon set last
	mon        uint32              // output object id of Monitor, 0 none
	subpix     Subpixel            // the last answer of subpixel
	presents   uint64              // frames presented
	age        int                 // of the current buffer's contents

	place wlPlace // sizes and session (wlsession_linux.go)

	// Client-side decorations, used when the compositor will not draw
	// a title bar for us.
	csd                                     bool
	frame                                   wlFrame // wlframe_linux.go
	maximized, fullscreen, tiled, activated bool
	suspended, resizing                     bool
	hover, press                            decoPart
	inContent                               bool
	grab                                    int          // buttons held that went down over the content
	held                                    []heldButton // those buttons, to release on a cancelled grab
	lastTitleClick                          time.Time
	minW, minH, maxW, maxH                  int
	tiSpec                                  *TextInputSpec

	// Hide and Show (wlshowhide_linux.go). appID is Options.AppID;
	// iconSrc the images of the last SetIcon, to set again on Show.
	// While hidden, the toplevel role is gone (top, xsurf and deco are
	// nil); keepMax and keepFull are its state when it was hidden, or
	// as asked for since.
	// frameGen tells a frame callback from before Hide from a new one.
	// remapped means Show has made a new toplevel that has had no buffer
	// yet: the next present damages it all and then sends holdToken, an
	// activation token kept for it.
	appID             string
	iconSrc           []*image.NRGBA
	hidden            bool
	keepMax, keepFull bool
	frameGen          uint64
	remapped          bool
	holdToken         string
	tokenReq          *wayland.ActivationToken
	tokenInput        bool // tokenReq names the latest input

	// dialog is the xdg_dialog_v1 of an owned window's toplevel, nil
	// without an owner or xdg-dialog-v1 (and while hidden).
	dialog *wayland.Dialog
	// mapped means the toplevel has had a buffer since makeToplevel
	// made it, or the popup since it was opened. xdg-shell treats an unmapped parent as none, so an owner
	// sends set_parent again to its owned windows when it maps.
	mapped bool
	// geomWaits means the window geometry was sent and the frame of that
	// size has not been committed (commitState).
	geomWaits bool

	// Popups.
	popup          *wayland.Popup
	parent         *wlWindow
	popupMargin    int
	popupW, popupH int // window geometry size
	pendX, pendY   int // from xdg_popup.configure, relative to the parent's geometry
	dismissed      bool
	grabbed        bool        // has an xdg_popup grab (grabFree)
	quiet          quietGrab   // a grab the app didn't ask for
	early          *earlyPopup // until a popup that waits for its parent is configured
	repositions    uint32
}

func (b *wlBackend) newWindow(w *Window, o Options) (windowBackend, error) {
	ww := &wlWindow{b: b, w: w, entered: map[uint32]bool{}, bufferScale: 1, csd: b.decoMgr == nil,
		minW: o.MinWidth, minH: o.MinHeight, maxW: o.MaxWidth, maxH: o.MaxHeight}
	var err error
	if ww.surface, err = b.comp.CreateSurface(); err != nil {
		return nil, err
	}
	b.windows[ww.surface.ID()] = ww
	ww.surface.OnEnter = func(id uint32) { ww.entered[id] = true; ww.updateScale(); ww.updateMonitor() }
	ww.surface.OnLeave = func(id uint32) { delete(ww.entered, id); ww.updateScale(); ww.updateMonitor() }
	ww.surface.OnPreferredBufferScale = func(s int32) { ww.preferredScale = s; ww.updateScale() }
	ww.appID = o.AppID
	ww.layer.w, ww.layer.h = o.Width, o.Height
	if w.layer != nil {
		err = ww.makeLayer()
	} else {
		err = ww.makeToplevel(o.Title)
	}
	if err != nil {
		return nil, err
	}
	if b.fracMgr != nil {
		if ww.frac, err = b.fracMgr.GetFractionalScale(ww.surface); err == nil {
			ww.frac.OnPreferredScale = func(s uint32) { ww.scale120 = s; ww.updateScale() }
		}
		ww.viewport, _ = b.viewporter.GetViewport(ww.surface)
	}
	ww.place.ownSize = o.SessionOwnSize
	if err := ww.openMaximized(o, false); err != nil {
		return nil, err
	}
	if err := ww.surface.Commit(); err != nil { // asks for the first configure
		return nil, err
	}
	if err := ww.awaitRole(); err != nil {
		return nil, err
	}
	if !ww.hasRole() {
		ww.close()
		b.app.queue = slices.DeleteFunc(b.app.queue, func(e Event) bool { return e.Target() == w })
		return nil, errLayerClosed
	}
	if err := ww.openMaximized(o, true); err != nil {
		return nil, err
	}
	w.wantFrame()
	return ww, nil
}

// makeToplevel gives ww's surface the xdg_toplevel role, with title,
// the app ID, size limits and server-side decorations where offered.
// The caller commits and waits for the first configure.
func (ww *wlWindow) makeToplevel(title string) error {
	b, w := ww.b, ww.w
	var err error
	if ww.xsurf, err = b.wm.GetXdgSurface(ww.surface); err != nil {
		return err
	}
	if ww.top, err = ww.xsurf.GetToplevel(); err != nil {
		return err
	}
	ww.top.OnConfigure = func(width, height int32, states []uint32) {
		ww.pendW, ww.pendH = int(width), int(height)
		ww.maximized, ww.fullscreen, ww.tiled, ww.activated, ww.suspended, ww.resizing = false, false, false, false, false, false
		for _, st := range states {
			switch st {
			case wayland.StateMaximized:
				ww.maximized = true
			case wayland.StateFullscreen:
				ww.fullscreen = true
			case wayland.StateActivated:
				ww.activated = true
			case wayland.StateSuspended:
				ww.suspended = true
			case wayland.StateResizing:
				ww.resizing = true
			case wayland.StateTiledLeft, wayland.StateTiledRight, wayland.StateTiledTop, wayland.StateTiledBot:
				ww.tiled = true
			}
		}
	}
	ww.top.OnConfigureBounds = func(w, h int32) { ww.place.boundW, ww.place.boundH = int(w), int(h) }
	ww.top.OnClose = func() { b.app.push(CloseEvent{w}) }
	ww.xsurf.OnConfigure = func(uint32) { ww.applyConfigure() }
	if err := ww.joinSession(); err != nil {
		return err
	}
	if title != "" {
		ww.top.SetTitle(title)
	}
	if ww.appID != "" {
		ww.top.SetAppID(ww.appID)
	}
	ww.startFrame()
	ww.sendMinSize()
	ww.sendMaxSize()
	ww.mapped = false
	ww.sendOwner()
	if b.decoMgr != nil {
		if ww.deco, err = b.decoMgr.GetToplevelDecoration(ww.top); err == nil {
			ww.deco.OnConfigure = ww.decoConfigured
			ww.frame.mode = ww.decoMode()
			ww.deco.SetMode(ww.frame.mode)
		}
	}
	return nil
}

func (ww *wlWindow) setMaximized(on bool) {
	if ww.hidden {
		ww.keepMax = on // for Show
		return
	}
	if ww.top == nil {
		return
	}
	if on {
		ww.top.SetMaximized()
	} else {
		ww.top.UnsetMaximized()
	}
}

func (ww *wlWindow) setFullscreen(on bool) {
	if ww.hidden {
		ww.keepFull = on // for Show
		return
	}
	if ww.top == nil {
		return
	}
	if on {
		ww.top.SetFullscreen(nil)
	} else {
		ww.top.UnsetFullscreen()
	}
}

func (ww *wlWindow) minimize() {
	if ww.top != nil {
		ww.top.SetMinimized()
	}
}

func (ww *wlWindow) applyConfigure() {
	w := ww.w
	first := !ww.configured
	ww.configured = true
	ww.keepFloatSize()
	nw, nh := w.width, w.height
	ww.applyFrame()
	if ww.firstFloat(first) || first && ww.ownSessionSize() || ww.frameLeftOther() {
		nw, nh = ww.ownSize(first)
	} else if ww.holdSize() {
		// The title bar has just come or gone. A window that also leaves
		// fullscreen floats at the size it had before.
		nw, nh = ww.ownSize(false)
	} else if ww.keepSetSize() {
		// The compositor repeats the size of its last configure while
		// the window floats; SetSize has replaced it.
	} else if ww.pendW > 0 && ww.pendH > 0 {
		// The configured size is the window geometry, title bar included.
		nw, nh = ww.pendW, max(1, ww.pendH-ww.titleH())
	} else {
		nw, nh = ww.ownSize(first)
	}
	nw, nh = ww.fitScale(nw, nh, w.scale)
	if nw != w.width || nh != w.height || first {
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, nw, nh, fw, fh})
	}
	w.wantFrame() // decorations may need redrawing too
	w.setState(WindowState{Maximized: ww.maximized, Fullscreen: ww.fullscreen, Tiled: ww.tiled})
	w.setSuspended(ww.suspended)
	ww.sendMinSize()
	ww.sendMaxSize()
	ww.sendGeometry(w.width, w.height)
}

func (ww *wlWindow) sendMinSize() {
	if ww.minW > 0 || ww.minH > 0 || ww.csd {
		ww.top.SetMinSize(int32(max(ww.minW, 1)), int32(max(ww.minH, 1)+ww.titleH()))
	}
}

// updateScale recomputes the window's scale from fractional scale, the
// preferred buffer scale, or the outputs it is on, in that order.
func (ww *wlWindow) updateScale() {
	var s float64
	switch {
	case ww.scale120 > 0 && ww.viewport != nil:
		s = float64(ww.scale120) / 120
	case ww.preferredScale > 0:
		s = float64(ww.preferredScale)
	default:
		s = 1
		for id := range ww.entered {
			if o := ww.b.outputs[id]; o != nil && float64(o.Info.Scale) > s {
				s = float64(o.Info.Scale)
			}
		}
	}
	if s != ww.w.scale {
		w := ww.w
		w.scale = s
		if nw, nh := ww.fitScale(w.width, w.height, s); ww.hasRole() && (nw < w.width || nh < w.height) { // only shrinks
			w.width, w.height = nw, nh
			if ww.top != nil {
				ww.sendGeometry(nw, nh)
			}
		}
		ww.b.app.push(ScaleEvent{w, s})
		// A layer surface that fills a side has no size before its first
		// configure, which then sends the event.
		if w.layer == nil || ww.configured {
			fw, fh := w.FramebufferSize()
			ww.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
		}
		w.wantFrame()
		if ww.b.ptrFocus == ww {
			ww.b.applyCursor() // a cursor picture is made for the scale
		}
	}
	ww.updateSubpixel() // outputs may have changed, at the same scale
}

// fitScale caps a content size so the whole buffer at scale s, title bar
// and margins included, fits wl_shm (#330).
func (ww *wlWindow) fitScale(w, h int, s float64) (int, int) {
	m := ww.marginW()
	return fitScale(w, h, 2*m, ww.titleH()+2*m, s)
}

// layout returns the buffer layout in device pixels: content size, margin
// and title bar height. The content's top left is (m, m+t).
func (ww *wlWindow) layout() (fw, fh, m, t int) {
	fw, fh, m, t, _, _ = ww.bufferLayout()
	return fw, fh, m, t
}

// bufferLayout is layout plus the whole buffer's size. The buffer is the
// logical surface (content, title bar and margins) times the scale,
// rounded once, as fractional-scale-v1 asks: rounding each part on its
// own can make it a pixel bigger than the viewport's destination times
// the scale, and the compositor then resamples the whole window. The
// content keeps its rounded size; the margins after the content absorb the
// difference, or the title bar where a maximized window has none, so that
// nothing after the content is left transparent (#353).
func (ww *wlWindow) bufferLayout() (fw, fh, m, t, bw, bh int) {
	fw, fh = ww.w.FramebufferSize()
	fw, fh = max(fw, 1), max(fh, 1)
	s := ww.w.scale
	lm, lt := ww.marginW(), ww.titleH()
	bw = max(scaled(ww.w.width+2*lm, s), fw)
	bh = max(scaled(ww.w.height+lt+2*lm, s), fh)
	m = min(scaled(lm, s), bw-fw)
	t = max(0, min(scaled(lt, s), bh-fh-m))
	if m == 0 && lt > 0 {
		t = bh - fh
	}
	return fw, fh, m, t, bw, bh
}

func (ww *wlWindow) framebuffer() (*gfx.Surface, error) {
	// Also with a buffer in hand: the Renderer may have come since.
	ww.stopRender()
	if ww.cur != nil {
		if ww.back.s != nil {
			return ww.back.s, nil
		}
		return ww.cur.view, nil
	}
	fw, fh, m, t, bw, bh := ww.bufferLayout()
	fits := func(sb *shmBuffer) bool { return sb.w == bw && sb.h == bh }
	for {
		// Drop idle buffers of the wrong size.
		keep := ww.buffers[:0]
		for _, sb := range ww.buffers {
			if !sb.busy && !fits(sb) {
				sb.destroy()
				continue
			}
			keep = append(keep, sb)
		}
		ww.buffers = keep
		var pick *shmBuffer
		for _, sb := range ww.buffers {
			if !sb.busy && fits(sb) {
				pick = sb
				break
			}
		}
		if pick == nil && len(ww.buffers) < 3 {
			sb, err := newShmBuffer(ww.b.shm, bw, bh)
			if err != nil {
				return nil, err
			}
			ww.buffers = append(ww.buffers, sb)
			pick = sb
		}
		if pick != nil {
			pick.setView(m, m+t, fw, fh)
			ww.cur = pick
			var on *gfx.Surface
			on, ww.age = ww.drawOn(pick)
			return on, nil
		}
		// Every buffer is still with the compositor; wait for a release.
		if err := ww.b.conn.Dispatch(); err != nil {
			return nil, err
		}
	}
}

func (ww *wlWindow) previousFrame() *gfx.Surface {
	if ww.presents == 0 {
		return nil
	}
	fw, fh, m, t := ww.layout()
	if b := &ww.back; b.s != nil {
		if b.shown && b.s.W == fw && b.s.H == fh {
			return b.s
		}
		return nil
	}
	for _, sb := range ww.buffers {
		if sb.frame == ww.presents && sb.viewAt == [4]int{m, m + t, fw, fh} {
			return sb.view
		}
	}
	return nil
}

func (ww *wlWindow) framebufferAge() int {
	if ww.cur == nil {
		return 0
	}
	return ww.age
}

// present shows the current buffer. damage, in logical content
// coordinates, limits what the compositor copies; nil means all of it.
func (ww *wlWindow) present(damage []gfx.Rect) error {
	ww.gpu.wanted, ww.gpu.asked = ww.gpu.asked, false
	if ww.gpu.canvas != nil {
		return ww.presentRender(damage)
	}
	if _, err := ww.framebuffer(); err != nil {
		return err
	}
	sb := ww.cur
	ww.cur = nil
	ww.leaveOutside()
	if ww.roleless() {
		// No role, so nothing may be attached. The buffer's contents
		// are no frame the age count knows.
		sb.frame, ww.back.shown = 0, false
		return nil
	}
	if ww.remapped || ww.gpu.fresh {
		damage = nil
	}
	ww.gpu.fresh = false
	if ww.back.s != nil {
		ww.judge(ww.back.s, damage)
	} else {
		ww.judge(sb.view, damage)
	}
	drawn := damage
	if ww.ownFrame() {
		// Decorations are redrawn only when they change, and then the
		// whole buffer is damaged.
		if k := ww.decoState(); !sb.hasDec || sb.deco != k {
			ww.drawDecorations(sb.surf)
			sb.deco, sb.hasDec = k, true
			damage = nil
		}
	} else {
		sb.hasDec = false
	}
	if ww.back.s != nil {
		if ww.takeFrame(sb, drawn) {
			damage = nil
		}
		if ww.corners() == (wlRadii{}) {
			ww.w.wantFrame() // on the buffers again
		}
	} else if ww.corners() != (wlRadii{}) {
		ww.w.wantFrame() // they came while it was drawn
	}
	if err := ww.surface.Attach(sb.buf, 0, 0); err != nil {
		return err
	}
	ww.presents++
	sb.frame, sb.busy = ww.presents, true
	if _, _, _, _, bw, bh := ww.bufferLayout(); sb.w != bw || sb.h != bh {
		ww.w.wantFrame() // the title bar came or went while it was drawn
	}
	v := sb.viewAt
	return ww.commitFrame(damage, image.Rect(v[0], v[1], v[0]+v[2], v[1]+v[3]), sb.w, sb.h)
}

// sendGeometry sends the window geometry for a content of w by h. It is
// applied with the next commit, which must bring the frame of that size
// (commitState).
func (ww *wlWindow) sendGeometry(w, h int) error {
	ww.geomWaits = true
	m := ww.marginW()
	return ww.xsurf.SetWindowGeometry(int32(m), int32(m), int32(w), int32(h+ww.titleH()))
}

// commitState commits state that needs no new frame, such as an icon. A
// commit applies everything sent before it. So while the window has had
// no frame, or its geometry waits for one, this leaves the state to that
// frame's commit: Mutter drops a geometry that comes before the first
// buffer, and then opens the window larger by the shadow's margins.
func (ww *wlWindow) commitState() error {
	if !ww.mapped || ww.geomWaits {
		return nil
	}
	return ww.surface.Commit()
}

// damageSpan widens the pixels from lo to hi, of a buffer of buf pixels that
// is shown at size logical units, by the few pixels KWin 5.27 needs (#676).
//
// It keeps damage in whole logical units, and turns it into pixels again by
// rounding start and length each on its own. A start on half a pixel then
// rounds up, as does the length to the buffer's end: the rectangle ends one
// pixel past the texture, OpenGL refuses all of it and the old content stays.
// So no edge may land on a unit that starts on half a pixel. The end counts
// too, since a region of several rectangles is cut anew at their edges.
func damageSpan(lo, hi, buf, size int) (int, int) {
	if buf == size {
		return lo, hi
	}
	b, n := int64(buf), int64(size)
	// KWin's matrices are 32-bit floats, so an edge right at a unit may go
	// to either side, and nearly half a pixel counts as half.
	const near = 256
	half := func(unit int64) bool {
		d := 2*(unit*b%n) - n
		return max(d, -d)*near/4 <= n
	}
	for ; lo > 0; lo-- {
		at := int64(lo) * n * near
		if !half((at-b)/(b*near)) && !half((at+b)/(b*near)) {
			break
		}
	}
	for ; hi < buf; hi++ {
		at := int64(hi)*n*near + b*near - 1 // rounds up
		if !half((at-b)/(b*near)) && !half((at+b)/(b*near)) {
			break
		}
	}
	return lo, hi
}

// commitFrame shows the buffer that was attached, of bw x bh pixels with
// the content at at. damage is as for present.
func (ww *wlWindow) commitFrame(damage []gfx.Rect, at image.Rectangle, bw, bh int) error {
	s := ww.surface
	dw, dh := bw, bh // the surface's size when it isn't a whole part of the buffer's
	if ww.viewport != nil && ww.scale120 > 0 {
		if ww.bufferScale != 1 {
			s.SetBufferScale(1)
			ww.bufferScale = 1
		}
		m, t := ww.marginW(), ww.titleH()
		dw, dh = ww.w.width+2*m, ww.w.height+t+2*m
		ww.viewport.SetDestination(int32(dw), int32(dh))
	} else if s.Version() >= 3 {
		if bs := int32(math.Round(ww.w.scale)); bs != ww.bufferScale && bs >= 1 {
			s.SetBufferScale(bs)
			ww.bufferScale = bs
		}
	}
	switch {
	case s.Version() >= 4 && damage != nil:
		for _, r := range deviceRects(damage, ww.w.scale, image.Rectangle{Max: at.Size()}) {
			r = r.Add(at.Min)
			r.Min.X, r.Max.X = damageSpan(r.Min.X, r.Max.X, bw, dw)
			r.Min.Y, r.Max.Y = damageSpan(r.Min.Y, r.Max.Y, bh, dh)
			s.DamageBuffer(int32(r.Min.X), int32(r.Min.Y), int32(r.Dx()), int32(r.Dy()))
		}
	case s.Version() >= 4:
		s.DamageBuffer(0, 0, int32(bw), int32(bh))
	default:
		s.Damage(0, 0, math.MaxInt32, math.MaxInt32)
	}
	ww.sendRegions(at, bw, bh)
	if !ww.frameWait {
		cb, err := s.Frame()
		if err != nil {
			return err
		}
		ww.frameWait = true
		gen := ww.frameGen
		cb.OnDone = func(uint32) {
			if gen != ww.frameGen {
				return // asked for before Hide
			}
			ww.frameWait = false
			ww.w.frameReady = true
		}
	}
	if err := s.Commit(); err != nil {
		return err
	}
	ww.geomWaits = false
	if ww.top != nil {
		ww.geomShown()
	}
	if ww.frame.settle == frameDraws {
		ww.awaitSettled()
	}
	if !ww.mapped {
		ww.mapped = true
		if ww.top != nil {
			ww.parentOwned()
		}
		ww.openEarly()
	}
	if ww.remapped {
		ww.remapped = false
		if t := ww.holdToken; t != "" {
			ww.holdToken = ""
			ww.b.activation.Activate(t, ww.surface)
		}
	}
	return nil
}

func (ww *wlWindow) setTitle(t string) {
	if ww.top != nil {
		ww.top.SetTitle(t)
	}
	if ww.titleH() > 0 {
		ww.w.wantFrame() // the title bar is ours
	}
}

func (ww *wlWindow) setCursor(c Cursor) {
	ww.cursor = c
	if ww.b.ptrFocus == ww {
		ww.b.applyCursor()
	}
	ww.b.applyToolCursors(ww)
}

func (ww *wlWindow) close() {
	b := ww.b
	if b.kbFocus == ww {
		b.kbFocus, b.repeatCode = nil, 0
	}
	b.touchWindowClosed(ww)
	if b.ptrFocus == ww {
		b.ptrFocus = nil
	}
	if b.finger.win == ww {
		b.finger = wlFinger{}
	}
	ww.dropLock() // before the surface it names
	ww.stopRender()
	b.dndClosed(ww)
	if ww.exported != nil {
		ww.exported.Destroy()
	}
	if ww.deco != nil {
		ww.deco.Destroy()
	}
	if ww.dialog != nil {
		ww.dialog.Destroy() // before its toplevel
		ww.dialog = nil
	}
	ww.dropBlur() // before its surface
	if ww.viewport != nil {
		ww.viewport.Destroy()
	}
	if ww.frac != nil {
		ww.frac.Destroy()
	}
	if ww.top != nil {
		ww.top.Destroy()
	}
	ww.leaveSession() // after its toplevel
	if ww.layer.surf != nil {
		ww.layer.surf.Destroy()
	}
	if ww.popup != nil {
		ww.popup.Destroy()
	}
	if ww.tokenReq != nil {
		ww.tokenReq.Destroy()
		ww.tokenReq = nil
	}
	if ww.xsurf != nil { // nil while hidden
		ww.xsurf.Destroy()
	}
	ww.surface.Destroy()
	for _, sb := range ww.buffers {
		sb.destroy()
	}
	ww.buffers, ww.cur = nil, nil
	ww.dropBack()
	ww.freeIcons()
	delete(b.windows, ww.surface.ID())
	if ww.w.renderer != nil {
		var left []*Window
		for _, x := range b.windows {
			left = append(left, x.w)
		}
		b.renderers.drop(ww.w.renderer, left)
	}
	b.conn.Roundtrip()
}

// --- shared-memory buffers ---

type shmBuffer struct {
	file   *memfd.File
	pool   *wayland.ShmPool
	buf    *wayland.Buffer
	w, h   int
	surf   *gfx.Surface // the whole buffer
	view   *gfx.Surface // the content area handed to the app
	viewAt [4]int
	busy   bool
	frame  uint64  // the window's present count when last shown; 0 never
	deco   decoKey // decorations drawn into it
	hasDec bool
	// corners are those cut out of it, for a frame drawn on wlBack.
	corners wlCornerKey
}

// setView points view at the content rectangle and resets its state.
// Moving the view loses the content's age.
func (sb *shmBuffer) setView(x, y, w, h int) {
	at := [4]int{x, y, w, h}
	if sb.view == nil || sb.viewAt != at {
		stride := sb.w * 4
		v := gfx.NewSurfaceFrom(sb.file.Data[y*stride+x*4:], w, h, stride)
		if sb.view == nil {
			sb.view = v
		} else {
			// Re-point the view the app may still hold rather than
			// make a new one, so that destroy can empty it (#158).
			sb.view.Pix, sb.view.Stride, sb.view.W, sb.view.H = v.Pix, v.Stride, v.W, v.H
		}
		sb.viewAt = at
		sb.frame = 0
	}
	sb.view.ResetState()
}

func newShmBuffer(shm *wayland.Shm, w, h int) (*shmBuffer, error) {
	size, err := shmSize(w, h)
	if err != nil {
		return nil, err
	}
	stride := w * 4
	f, err := memfd.Create("radui-fb", size)
	if err != nil {
		return nil, err
	}
	pool, err := shm.CreatePool(f.FD, int32(size))
	if err != nil {
		f.Close()
		return nil, err
	}
	buf, err := pool.CreateBuffer(0, int32(w), int32(h), int32(stride), wayland.FormatARGB8888)
	if err != nil {
		f.Close()
		return nil, err
	}
	pool.Destroy() // the buffer keeps the memory alive
	sb := &shmBuffer{file: f, buf: buf, w: w, h: h}
	sb.surf = gfx.NewSurfaceFrom(f.Data, w, h, stride)
	buf.OnRelease = func() { sb.busy = false }
	return sb, nil
}

// destroy releases the buffer and its memory. A second call does nothing:
// the id and the fd may belong to other objects by then.
func (sb *shmBuffer) destroy() {
	if sb.buf == nil {
		return
	}
	sb.buf.Destroy()
	// The app may still hold the view, and the window the whole
	// surface; empty both before the memory is unmapped (#158).
	emptySurface(sb.view)
	emptySurface(sb.surf)
	sb.file.Close()
	sb.buf = nil
}

// --- keyboard ---

func (b *wlBackend) setupKeyboard(k *wayland.Keyboard) {
	k.OnKeymap = func(format uint32, fd int, size uint32) {
		if format != wayland.KeymapXKBv1 {
			closeFD(fd)
			return
		}
		text, err := wayland.ReadKeymap(fd, size)
		if err != nil {
			return
		}
		km, err := xkb.Parse(text)
		if err != nil {
			return
		}
		b.keymap = km
		if b.compose == nil {
			if t, err := compose.Load(); err == nil {
				b.compose = t.NewState()
			}
		}
	}
	k.OnEnter = func(serial, surf uint32, _ []uint32) {
		b.serial = serial
		b.kbSurface = surf
		ww := b.windows[surf]
		if ww != nil {
			ww = ww.keysTo()
		}
		if b.kbLeaving {
			if ww != nil && ww == b.kbFocus {
				b.kbLeaving = false
				return // it never left, for the app
			}
			b.keysLeft()
		}
		if ww != nil {
			b.kbFocus = ww
			ww.w.focused = true
			b.app.push(FocusEvent{ww.w, true})
		}
	}
	k.OnLeave = func(_, surf uint32) {
		if b.keysMayStay(surf) {
			b.kbLeaving = true // the enter comes with it
			return
		}
		b.keyboardGone(b.windows[surf])
	}
	k.OnModifiers = func(_, dep, lat, loc, group uint32) {
		b.xmods, b.xgroup = (dep|lat|loc)&0xff, group
		old := b.mods
		b.mods = 0
		for bit, m := range map[uint32]Mods{
			xkb.ModShift: ModShift, xkb.ModControl: ModCtrl, xkb.ModMod1: ModAlt,
			xkb.ModMod4: ModSuper, xkb.ModLock: ModCapsLock, xkb.ModMod2: ModNumLock,
		} {
			if b.xmods&bit != 0 {
				b.mods |= m
			}
		}
		if d := &b.clip.dnd; b.mods != old && d.win != nil && d.entered {
			b.pushDropMove() // the drag rests: only the keys changed
		}
	}
	k.OnRepeatInfo = func(rate, delay int32) { b.repeatRate, b.repeatDelay = rate, delay }
	k.OnKey = func(serial, _, key, state uint32) {
		b.serial, b.quietSerial = serial, serial
		if state == wayland.KeyPressed {
			b.grabSerial = serial
		}
		ww := b.kbFocus
		if ww == nil {
			return
		}
		code := key + 8
		pressed := state == wayland.KeyPressed
		if !b.trackKey(code, pressed) {
			return // a release of a key pressed before we had focus
		}
		b.keyEvent(ww, code, pressed, false)
		if pressed && b.keymap != nil && b.repeats(code) && b.repeatRate > 0 {
			b.repeatCode = code
			b.repeatNext = time.Now().Add(time.Duration(b.repeatDelay) * time.Millisecond)
		} else if !pressed && code == b.repeatCode {
			b.repeatCode = 0
		}
	}
}

// keyboardGone handles a leave: ww, if there is one, loses the keyboard.
func (b *wlBackend) keyboardGone(ww *wlWindow) {
	if ww != nil {
		b.keyboardLeft(ww)
		ww.unlockPointer() // the lock ends with the focus, as elsewhere
	}
	b.kbFocus, b.kbLeaving, b.repeatCode, b.keysDown = nil, false, 0, b.keysDown[:0]
	b.compose.Reset()
}

// keyboardLeft is the focus loss of ww: keys still down are released, so
// the app never sees a modifier or key stuck down, and it hears that the
// window lost focus.
func (b *wlBackend) keyboardLeft(ww *wlWindow) {
	n := len(b.app.queue)
	for _, code := range b.keysDown {
		b.keyEvent(ww, code, false, false)
	}
	b.app.loseKeys(n)
	b.mods = 0
	ww.w.focused = false
	b.app.push(FocusEvent{ww.w, false})
}

// keyboardLost cleans up after the seat drops its keyboard without a
// leave event.
func (b *wlBackend) keyboardLost() {
	if b.kbFocus != nil {
		b.keyboardLeft(b.kbFocus)
	}
	b.kbFocus, b.kbLeaving, b.repeatCode, b.keysDown = nil, false, 0, b.keysDown[:0]
	b.compose.Reset()
}

// keyEvent reports a key and, for presses, the text it types after Caps
// Lock and Compose (dead keys) are applied. code is an XKB keycode.
func (b *wlBackend) keyEvent(ww *wlWindow, code uint32, pressed, repeat bool) {
	key := KeyUnknown
	var base uint32
	if b.keymap != nil {
		base, _ = b.keymap.Lookup(code-8, b.xgroup, 0)
		key = linuxKey(code-8, func(code uint32, group int) uint32 {
			g := b.xgroup
			if group >= 0 {
				g = uint32(group)
			}
			s, _ := b.keymap.Lookup(code, g, 0)
			return s
		})
	}
	b.app.push(KeyEvent{Window: ww.w, Key: key, Code: code - 8, Pressed: pressed, Repeat: repeat, Mods: b.mods,
		Layout: b.keyLayout(code-8, pressed)})
	if !pressed || b.keymap == nil || xkb.IsModifier(base) {
		return
	}
	sym, consumed := b.keymap.Lookup(code-8, b.xgroup, b.xmods)
	if b.xmods&xkb.ModLock != 0 && consumed&xkb.ModLock == 0 {
		sym = xkb.ToUpper(sym)
	}
	// Ctrl or Alt combinations are shortcuts, not text, unless the key's
	// type used those modifiers to pick its level (AltGr on some layouts).
	if sym >= 0xffaa && sym <= 0xffbd {
		// KP_Add and its like have a type with Ctrl and Alt in it, for the
		// two together (XF86Next_VMode). Either alone picks no level.
		consumed = 0
	}
	if b.xmods&^consumed&(xkb.ModControl|xkb.ModMod1|xkb.ModMod4) != 0 {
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

// keyLayout is the KeyLayout of the key with an evdev code.
func (b *wlBackend) keyLayout(code uint32, pressed bool) KeyLayout {
	return layoutOf(evdevPosition(code), b.mods, pressed, func(m Mods, others bool) rune {
		if b.keymap == nil {
			return 0
		}
		var x uint32
		if others {
			x = b.xmods & (xkb.ModMod3 | xkb.ModMod5) // AltGr and the like
		}
		for _, v := range [...]struct {
			m Mods
			x uint32
		}{{ModShift, xkb.ModShift}, {ModCtrl, xkb.ModControl}, {ModAlt, xkb.ModMod1}, {ModSuper, xkb.ModMod4},
			{ModCapsLock, xkb.ModLock}, {ModNumLock, xkb.ModMod2}} {
			if m&v.m != 0 {
				x |= v.x
			}
		}
		sym, consumed := b.keymap.Lookup(code, b.xgroup, x)
		if x&xkb.ModLock != 0 && consumed&xkb.ModLock == 0 {
			sym = xkb.ToUpper(sym)
		}
		return xkb.Rune(sym)
	})
}

// trackKey records a key going down or up, and reports whether the
// event should reach the app: a release is dropped when its press went to
// another window before focus arrived.
func (b *wlBackend) trackKey(code uint32, pressed bool) bool {
	for i, c := range b.keysDown {
		if c == code {
			if !pressed {
				b.keysDown = append(b.keysDown[:i], b.keysDown[i+1:]...)
			}
			return true
		}
	}
	if pressed {
		b.keysDown = append(b.keysDown, code)
		return true
	}
	return false
}

// repeats reports whether a key auto-repeats: everything but modifiers.
func (b *wlBackend) repeats(code uint32) bool {
	sym, _ := b.keymap.Lookup(code-8, b.xgroup, 0)
	return sym != 0 && !xkb.IsModifier(sym)
}

func printable(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return false
		}
	}
	return true
}

func (b *wlBackend) tickRepeat() {
	if b.repeatCode == 0 || b.kbFocus == nil || b.repeatRate <= 0 {
		return
	}
	interval := time.Second / time.Duration(b.repeatRate)
	now := time.Now()
	for n := 0; !now.Before(b.repeatNext) && n < 8; n++ {
		b.keyEvent(b.kbFocus, b.repeatCode, true, true)
		b.repeatNext = b.repeatNext.Add(interval)
	}
	if !now.Before(b.repeatNext) {
		b.repeatNext = now.Add(interval) // fell far behind; resynchronize
	}
}

// --- pointer ---

type heldButton struct {
	code uint32 // evdev button code
	btn  Button
}

// pointerButton routes a mouse button to the app or to the decorations.
// While a button that went down over the content is held, the compositor
// keeps sending this surface the pointer wherever it goes; those events,
// the release above all, belong to the app, or a drag that leaves the
// window would never end.
func (ww *wlWindow) pointerButton(serial, button uint32, pressed bool) {
	b := ww.b
	if ww.grab == 0 && !ww.inContent {
		ww.decoButton(serial, button, pressed)
		return
	}
	if ww.grab == 0 && !pressed {
		return // of a press whose release the app has had, at the start of a drag
	}
	var btn Button
	switch button {
	case wayland.BtnLeft:
		btn = ButtonLeft
	case wayland.BtnRight:
		btn = ButtonRight
	case wayland.BtnMiddle:
		btn = ButtonMiddle
	case wayland.BtnSide, wayland.BtnBack:
		btn = ButtonBack
	case wayland.BtnExtra, wayland.BtnForward:
		btn = ButtonForward
	default:
		btn = ButtonOther
	}
	x, y := ww.contentPos()
	b.app.push(ButtonEvent{ww.w, btn, pressed, x, y, b.mods})
	if pressed {
		ww.grab++
		ww.held = append(ww.held, heldButton{button, btn})
	} else if ww.grab > 0 {
		for i, h := range ww.held {
			if h.code == button {
				ww.held = append(ww.held[:i], ww.held[i+1:]...)
				break
			}
		}
		if ww.grab--; ww.grab == 0 {
			ww.pointerMoved() // the pointer may have ended up elsewhere
		}
	}
}

func (b *wlBackend) setupPointer(p *wayland.Pointer) {
	p.OnEnter = func(serial, surf uint32, x, y wayland.Fixed) {
		ww := b.windows[surf]
		if ww == nil {
			return
		}
		b.ptrFocus, b.enterSerial = ww, serial
		b.ptrX, b.ptrY = x.Float(), y.Float()
		ww.pointerMoved()
	}
	p.OnLeave = func(_, surf uint32) {
		b.endFingerScroll()
		if ww := b.windows[surf]; ww != nil {
			ww.pointerLeft()
		}
		b.ptrFocus = nil
	}
	p.OnMotion = func(_ uint32, x, y wayland.Fixed) {
		b.ptrX, b.ptrY = x.Float(), y.Float()
		if ww := b.ptrFocus; ww != nil {
			ww.pointerMoved()
		}
	}
	p.OnButton = func(serial, _, button, state uint32) {
		b.serial = serial
		if state == wayland.ButtonPressed {
			b.pressSerial, b.grabSerial, b.pressButton = serial, serial, button
			b.quietSerial = serial
		} else if b.dragging() && button == b.pressButton {
			// The compositor keeps the release that ends a drag: it had
			// sent this one before it read start_drag, and ignored that.
			b.clip.dnd.src.OnCancelled()
		}
		ww := b.ptrFocus
		if ww == nil {
			return
		}
		if part, _ := ww.hit(b.ptrX, b.ptrY); part == partContent && !ww.inContent && ww.grab == 0 && state == wayland.ButtonPressed {
			ww.pointerMoved() // it hasn't moved since a drag that ended over ww
		}
		ww.pointerButton(serial, button, state == wayland.ButtonPressed)
	}
	p.OnAxis = func(t, axis uint32, v wayland.Fixed) {
		if axis > 1 {
			return
		}
		b.scroll.value[axis] += v.Float()
		b.scroll.any, b.scroll.time = true, t
		if p.Version() < 5 {
			b.flushScroll()
		}
	}
	p.OnAxisSource = func(src uint32) { b.scroll.source, b.scroll.hasSource = src, true }
	p.OnAxisStop = func(t, axis uint32) {
		if axis <= 1 {
			b.scroll.stop[axis], b.scroll.time = true, t
		}
	}
	p.OnAxisDiscrete = func(axis uint32, d int32) {
		if axis <= 1 && p.Version() < 8 {
			b.scroll.steps[axis] += float64(d)
			b.scroll.hasSteps[axis] = true
		}
	}
	p.OnAxisValue120 = func(axis uint32, v int32) {
		if axis <= 1 {
			b.scroll.steps[axis] += float64(v) / 120
			b.scroll.hasSteps[axis] = true
		}
	}
	p.OnFrame = b.flushScroll
}

// pointerLost is wl_pointer.leave for a pointer that went away without
// sending one (the seat lost the capability with the pointer over a
// window): the window it was over releases the buttons the app saw
// pressed and gets its PointerLeave, and a half-received scroll frame is
// dropped.
func (b *wlBackend) pointerLost() {
	b.endFingerScroll()
	if b.ptrFocus != nil {
		b.ptrFocus.pointerLeft()
	}
	b.ptrFocus = nil
	b.scroll = scrollAccum{}
}

// flushScroll turns the axis events of one pointer frame into a
// ScrollEvent.
func (b *wlBackend) flushScroll() {
	s := b.scroll
	b.scroll = scrollAccum{}
	stopped := s.stop != [2]bool{}
	if !s.any && !stopped {
		return
	}
	at := b.clock.at(s.time)
	ww := b.ptrFocus
	var d [2]float64
	if s.any && ww != nil && ww.inContent {
		for i := 0; i < 2; i++ {
			if s.hasSteps[i] {
				d[i] = s.steps[i]
			} else {
				d[i] = s.value[i] / 10 // compositors send about 10 units per line
			}
		}
	}
	moved := d != [2]float64{}
	// Without a source, the frame belongs to the scroll going on.
	finger := b.finger.win != nil
	if s.hasSource {
		finger = s.source == wayland.AxisSourceFinger
	}
	if moved && finger {
		b.fingerMoved(ww, d, at)
	}
	end := finger && b.fingerStopped(s.stop)
	if end {
		ww = b.finger.win // the pointer may be on the decorations by now
		b.finger = wlFinger{}
	} else if !moved {
		return
	}
	precise := end || s.source == wayland.AxisSourceFinger || s.source == wayland.AxisSourceContinuous
	x, y := ww.contentPos()
	b.app.push(ScrollEvent{Window: ww.w, DX: d[1], DY: d[0], Precise: precise, X: x, Y: y, Mods: b.mods, Time: at, End: end})
}

var cursorShapes = [...]uint32{
	CursorDefault: wayland.CursorDefault, CursorText: wayland.CursorText,
	CursorPointer: wayland.CursorPointer, CursorCrosshair: wayland.CursorCrosshair,
	CursorMove: wayland.CursorMove, CursorWait: wayland.CursorWait,
	CursorNotAllowed: wayland.CursorNotAllowed, CursorResizeEW: wayland.CursorEWResize,
	CursorResizeNS: wayland.CursorNSResize, CursorResizeNESW: wayland.CursorNESWResize,
	CursorResizeNWSE: wayland.CursorNWSEResize,
	CursorHelp:       wayland.CursorHelp, CursorContextMenu: wayland.CursorContextMenu,
	CursorProgress: wayland.CursorProgress, CursorCell: wayland.CursorCell,
	CursorVerticalText: wayland.CursorVerticalText, CursorAlias: wayland.CursorAlias,
	CursorCopy: wayland.CursorCopy, CursorNoDrop: wayland.CursorNoDrop,
	CursorGrab: wayland.CursorGrab, CursorGrabbing: wayland.CursorGrabbing,
	CursorAllScroll: wayland.CursorAllScroll, CursorResizeCol: wayland.CursorColResize,
	CursorResizeRow: wayland.CursorRowResize, CursorResizeN: wayland.CursorNResize,
	CursorResizeE: wayland.CursorEResize, CursorResizeS: wayland.CursorSResize,
	CursorResizeW: wayland.CursorWResize, CursorResizeNE: wayland.CursorNEResize,
	CursorResizeNW: wayland.CursorNWResize, CursorResizeSE: wayland.CursorSEResize,
	CursorResizeSW: wayland.CursorSWResize, CursorZoomIn: wayland.CursorZoomIn,
	CursorZoomOut: wayland.CursorZoomOut,
}

func (b *wlBackend) applyCursor() {
	ww := b.ptrFocus
	if ww == nil || b.pointer == nil {
		return
	}
	c := ww.effectiveCursor()
	if ww.plock.locked {
		c = CursorHidden
	}
	if c == CursorHidden {
		b.pointer.SetCursor(b.enterSerial, nil, 0, 0)
		return
	}
	if c.isCustom() {
		if b.customCursor(ww, c) {
			return
		}
		c = CursorDefault // released, or the image could not be made
	}
	if int(c) >= len(cursorShapes) {
		c = CursorDefault // no such shape
	}
	if b.cursorDev != nil {
		b.cursorDev.SetShape(b.enterSerial, cursorShapes[c])
		return
	}
	if !b.themeCursor(ww, c) {
		b.fallbackCursor(ww)
	}
}

// fallbackCursor draws a plain arrow when the compositor cannot draw
// named cursors for us and the cursor theme has none either.
func (b *wlBackend) fallbackCursor(ww *wlWindow) {
	scale := max(1, int(math.Ceil(ww.w.scale)))
	if b.cursorSurf == nil || b.cursorScale != scale {
		if b.cursorSurf == nil {
			s, err := b.comp.CreateSurface()
			if err != nil {
				return
			}
			b.cursorSurf = s
		}
		if b.cursorBuf != nil {
			b.cursorBuf.destroy()
			b.cursorBuf = nil // a failure below must not leave it to be destroyed again
		}
		size := 24 * scale
		sb, err := newShmBuffer(b.shm, size, size)
		if err != nil {
			return
		}
		b.cursorBuf, b.cursorScale = sb, scale
		fb := sb.surf
		fb.Clear(gfx.Transparent)
		fb.Scale(float64(scale), float64(scale))
		var p gfx.Path
		p.MoveTo(1, 1).LineTo(1, 18).LineTo(5.5, 14).LineTo(8.5, 21).LineTo(11.5, 19.8).
			LineTo(8.6, 13).LineTo(14.5, 13).Close()
		fb.Fill(&p, gfx.RGB(0, 0, 0))
		fb.Stroke(&p, gfx.StrokeStyle{Width: 1.2, Join: gfx.RoundJoin}, gfx.RGB(255, 255, 255))
		if b.cursorSurf.Version() >= 3 {
			b.cursorSurf.SetBufferScale(int32(scale))
		}
		b.cursorSurf.Attach(sb.buf, 0, 0)
		b.cursorSurf.Damage(0, 0, 24, 24)
		b.cursorSurf.Commit()
	}
	b.pointer.SetCursor(b.enterSerial, b.cursorSurf, 1, 1)
}

func closeFD(fd int) { _ = fdClose(fd) }

func (ww *wlWindow) pending() bool {
	return ww.early != nil || ww.frameWait || ww.gpu.wanted && ww.gpu.canvas == nil && ww.startRender() && !renderReady(ww)
}

// exportHandle exports the toplevel with xdg-foreign, once, and returns
// "wayland:HANDLE" for the desktop portal.
func (ww *wlWindow) native() uintptr { return 0 }

func (ww *wlWindow) exportHandle() string {
	b := ww.b
	if b.exporter == nil {
		return ""
	}
	if ww.hidden || ww.w.layer != nil {
		return "" // only a toplevel can be exported
	}
	if ww.exported == nil {
		x, err := b.exporter.ExportToplevel(ww.surface)
		if err != nil {
			return ""
		}
		ww.exported = x
		// The handle comes straight back.
		if b.conn.Roundtrip() != nil {
			return ""
		}
	}
	if ww.exported.Handle == "" {
		return ""
	}
	return "wayland:" + ww.exported.Handle
}

// sendOwner gives an owned window's new toplevel its owner as parent
// and, with xdg-dialog-v1, marks it a dialog, modal when asked. An
// owner that is hidden has no toplevel; the window is then shown again
// only after its owner (Window.Show). An owner without a buffer yet
// (just made or shown again) sends set_parent when it maps
// (parentOwned). A tool window (Options.ToolWindow) gets the parent
// but no xdg_dialog_v1: it is not a dialog.
func (ww *wlWindow) sendOwner() {
	ow := ww.w.owner
	if ow == nil {
		return
	}
	if o, ok := ow.be.(*wlWindow); ok && o.top != nil && o.mapped {
		ww.top.SetParent(o.top)
	}
	if dm := ww.b.dialogMgr; dm != nil && !ww.w.tool {
		d, err := dm.GetDialog(ww.top)
		if err != nil {
			return
		}
		ww.dialog = d
		if ww.w.modal {
			d.SetModal()
		}
	}
}

// parentOwned sends set_parent to the toplevels of the windows ww's
// window owns, now that ww is mapped.
func (ww *wlWindow) parentOwned() {
	for _, w := range ww.w.owned {
		if o, ok := w.be.(*wlWindow); ok && o.top != nil {
			o.top.SetParent(ww.top)
		}
	}
}
