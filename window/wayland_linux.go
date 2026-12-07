//go:build linux

package window

import (
	"errors"

	"math"
	"time"

	"git.radon.win/radon/radlib-go/memfd"
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/platform/wayland"
	"git.radon.win/radon/radui-go/platform/xkb"
)

func newBackend(a *App) (backend, error) { return newWayland(a) }

type wlBackend struct {
	app     *App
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
	cursorDev  *wayland.CursorShapeDevice
	outputs    map[uint32]*wayland.Output // by object id

	windows map[uint32]*wlWindow // by wl_surface id

	// Keyboard.
	keymap      *xkb.Keymap
	xstate      *xkb.State
	kbFocus     *wlWindow
	mods        Mods
	repeatRate  int32
	repeatDelay int32
	repeatCode  uint32
	repeatNext  time.Time

	// Pointer.
	ptrFocus    *wlWindow
	ptrX, ptrY  float64
	enterSerial uint32
	scroll      scrollAccum

	// Fallback cursor when cursor-shape-v1 is missing.
	cursorSurf  *wayland.Surface
	cursorBuf   *shmBuffer
	cursorScale int
}

type scrollAccum struct {
	value    [2]float64 // surface units
	steps    [2]float64 // wheel notches, from discrete or value120
	hasSteps [2]bool
	source   uint32
	any      bool
}

func newWayland(a *App) (*wlBackend, error) {
	display, err := wayland.Dial()
	if err != nil {
		return nil, err
	}
	b := &wlBackend{
		app: a, display: display, conn: display.Conn(),
		outputs: map[uint32]*wayland.Output{}, windows: map[uint32]*wlWindow{},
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
	for _, g := range b.reg.Globals {
		if g.Interface == "wl_output" {
			b.bindOutput(g)
		}
	}
	b.reg.OnGlobal = func(g wayland.Global) {
		if g.Interface == "wl_output" {
			b.bindOutput(g)
		}
	}
	if s := (&wayland.Seat{}); bind("wl_seat", 9, &s.Proxy, s) {
		b.seat = s
		s.OnCapabilities = b.seatCaps
	}
	if err := b.conn.Roundtrip(); err != nil {
		b.conn.Close()
		return nil, err
	}
	return b, nil
}

func (b *wlBackend) bindOutput(g wayland.Global) {
	o := &wayland.Output{}
	if b.reg.Bind(g, 4, &o.Proxy, o) != nil {
		return
	}
	b.outputs[o.ID()] = o
	o.OnDone = func() {
		for _, w := range b.windows {
			w.updateScale()
		}
	}
}

func (b *wlBackend) seatCaps(caps uint32) {
	if caps&wayland.SeatPointer != 0 && b.pointer == nil {
		if p, err := b.seat.GetPointer(); err == nil {
			b.pointer = p
			b.setupPointer(p)
			if b.cursorMgr != nil {
				b.cursorDev, _ = b.cursorMgr.GetPointer(p)
			}
		}
	} else if caps&wayland.SeatPointer == 0 && b.pointer != nil {
		if b.cursorDev != nil {
			b.cursorDev.Destroy()
			b.cursorDev = nil
		}
		b.pointer.Release()
		b.pointer, b.ptrFocus = nil, nil
	}
	if caps&wayland.SeatKeyboard != 0 && b.keyboard == nil {
		if k, err := b.seat.GetKeyboard(); err == nil {
			b.keyboard = k
			b.setupKeyboard(k)
		}
	} else if caps&wayland.SeatKeyboard == 0 && b.keyboard != nil {
		b.keyboard.Release()
		b.keyboard, b.kbFocus = nil, nil
		b.repeatCode = 0
	}
}

func (b *wlBackend) wait(timeout time.Duration) error {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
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
		b.tickRepeat()
		if timeout == 0 || len(b.app.queue) > 0 || b.app.frameDue() || len(b.app.windows) == 0 {
			return nil
		}
		if timeout > 0 && !time.Now().Before(deadline) {
			return nil
		}
	}
}

func (b *wlBackend) close() {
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
	for _, o := range b.outputs {
		o.Release()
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
	cursor    Cursor
}

func (b *wlBackend) newWindow(w *Window, o Options) (windowBackend, error) {
	ww := &wlWindow{b: b, w: w, entered: map[uint32]bool{}, bufferScale: 1}
	var err error
	if ww.surface, err = b.comp.CreateSurface(); err != nil {
		return nil, err
	}
	b.windows[ww.surface.ID()] = ww
	ww.surface.OnEnter = func(id uint32) { ww.entered[id] = true; ww.updateScale() }
	ww.surface.OnLeave = func(id uint32) { delete(ww.entered, id); ww.updateScale() }
	ww.surface.OnPreferredBufferScale = func(s int32) { ww.preferredScale = s; ww.updateScale() }
	if ww.xsurf, err = b.wm.GetXdgSurface(ww.surface); err != nil {
		return nil, err
	}
	if ww.top, err = ww.xsurf.GetToplevel(); err != nil {
		return nil, err
	}
	ww.top.OnConfigure = func(width, height int32, _ []uint32) {
		ww.pendW, ww.pendH = int(width), int(height)
	}
	ww.top.OnClose = func() { b.app.push(CloseEvent{w}) }
	ww.xsurf.OnConfigure = func(uint32) { ww.applyConfigure() }
	if o.Title != "" {
		ww.top.SetTitle(o.Title)
	}
	if o.AppID != "" {
		ww.top.SetAppID(o.AppID)
	}
	if o.MinWidth > 0 || o.MinHeight > 0 {
		ww.top.SetMinSize(int32(o.MinWidth), int32(o.MinHeight))
	}
	if o.MaxWidth > 0 || o.MaxHeight > 0 {
		ww.top.SetMaxSize(int32(o.MaxWidth), int32(o.MaxHeight))
	}
	if b.decoMgr != nil {
		if ww.deco, err = b.decoMgr.GetToplevelDecoration(ww.top); err == nil {
			ww.deco.SetMode(wayland.DecorationServerSide)
		}
	}
	if b.fracMgr != nil {
		if ww.frac, err = b.fracMgr.GetFractionalScale(ww.surface); err == nil {
			ww.frac.OnPreferredScale = func(s uint32) { ww.scale120 = s; ww.updateScale() }
		}
		ww.viewport, _ = b.viewporter.GetViewport(ww.surface)
	}
	if err := ww.surface.Commit(); err != nil { // asks for the first configure
		return nil, err
	}
	for !ww.configured {
		if err := b.conn.Dispatch(); err != nil {
			return nil, err
		}
	}
	w.frameReady = true
	return ww, nil
}

func (ww *wlWindow) applyConfigure() {
	w := ww.w
	first := !ww.configured
	ww.configured = true
	nw, nh := w.width, w.height
	if ww.pendW > 0 && ww.pendH > 0 {
		nw, nh = ww.pendW, ww.pendH
	}
	if nw != w.width || nh != w.height || first {
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, nw, nh, fw, fh})
		w.frameReady = true
	}
	if ww.xsurf != nil {
		ww.xsurf.SetWindowGeometry(0, 0, int32(w.width), int32(w.height))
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
		ww.b.app.push(ScaleEvent{w, s})
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, w.width, w.height, fw, fh})
		w.frameReady = true
	}
}

func (ww *wlWindow) framebuffer() (*gfx.Surface, error) {
	if ww.cur != nil {
		return ww.cur.surf, nil
	}
	fw, fh := ww.w.FramebufferSize()
	if fw <= 0 || fh <= 0 {
		fw, fh = 1, 1
	}
	for {
		// Drop idle buffers of the wrong size.
		keep := ww.buffers[:0]
		for _, sb := range ww.buffers {
			if !sb.busy && (sb.w != fw || sb.h != fh) {
				sb.destroy()
				continue
			}
			keep = append(keep, sb)
		}
		ww.buffers = keep
		for _, sb := range ww.buffers {
			if !sb.busy && sb.w == fw && sb.h == fh {
				ww.cur = sb
				return sb.surf, nil
			}
		}
		if len(ww.buffers) < 3 {
			sb, err := newShmBuffer(ww.b.shm, fw, fh)
			if err != nil {
				return nil, err
			}
			ww.buffers = append(ww.buffers, sb)
			ww.cur = sb
			return sb.surf, nil
		}
		// Every buffer is still with the compositor; wait for a release.
		if err := ww.b.conn.Dispatch(); err != nil {
			return nil, err
		}
	}
}

func (ww *wlWindow) present() error {
	if _, err := ww.framebuffer(); err != nil {
		return err
	}
	sb := ww.cur
	ww.cur = nil
	s := ww.surface
	if ww.viewport != nil && ww.scale120 > 0 {
		if ww.bufferScale != 1 {
			s.SetBufferScale(1)
			ww.bufferScale = 1
		}
		ww.viewport.SetDestination(int32(ww.w.width), int32(ww.w.height))
	} else if s.Version() >= 3 {
		if bs := int32(math.Round(ww.w.scale)); bs != ww.bufferScale && bs >= 1 {
			s.SetBufferScale(bs)
			ww.bufferScale = bs
		}
	}
	if err := s.Attach(sb.buf, 0, 0); err != nil {
		return err
	}
	if s.Version() >= 4 {
		s.DamageBuffer(0, 0, int32(sb.w), int32(sb.h))
	} else {
		s.Damage(0, 0, int32(ww.w.width), int32(ww.w.height))
	}
	if !ww.frameWait {
		cb, err := s.Frame()
		if err != nil {
			return err
		}
		ww.frameWait = true
		cb.OnDone = func(uint32) {
			ww.frameWait = false
			ww.w.frameReady = true
		}
	}
	sb.busy = true
	return s.Commit()
}

func (ww *wlWindow) setTitle(t string) { ww.top.SetTitle(t) }

func (ww *wlWindow) setCursor(c Cursor) {
	ww.cursor = c
	if ww.b.ptrFocus == ww {
		ww.b.applyCursor()
	}
}

func (ww *wlWindow) close() {
	b := ww.b
	if b.kbFocus == ww {
		b.kbFocus, b.repeatCode = nil, 0
	}
	if b.ptrFocus == ww {
		b.ptrFocus = nil
	}
	if ww.deco != nil {
		ww.deco.Destroy()
	}
	if ww.viewport != nil {
		ww.viewport.Destroy()
	}
	if ww.frac != nil {
		ww.frac.Destroy()
	}
	ww.top.Destroy()
	ww.xsurf.Destroy()
	ww.surface.Destroy()
	for _, sb := range ww.buffers {
		sb.destroy()
	}
	ww.buffers, ww.cur = nil, nil
	delete(b.windows, ww.surface.ID())
	b.conn.Roundtrip()
}

// --- shared-memory buffers ---

type shmBuffer struct {
	file *memfd.File
	pool *wayland.ShmPool
	buf  *wayland.Buffer
	w, h int
	surf *gfx.Surface
	busy bool
}

func newShmBuffer(shm *wayland.Shm, w, h int) (*shmBuffer, error) {
	stride := w * 4
	size := stride * h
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

func (sb *shmBuffer) destroy() {
	sb.buf.Destroy()
	sb.file.Close()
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
		b.keymap, b.xstate = km, xkb.NewState(km)
	}
	k.OnEnter = func(_, surf uint32, _ []uint32) {
		if ww := b.windows[surf]; ww != nil {
			b.kbFocus = ww
			ww.w.focused = true
			b.app.push(FocusEvent{ww.w, true})
		}
	}
	k.OnLeave = func(_, surf uint32) {
		if ww := b.windows[surf]; ww != nil {
			ww.w.focused = false
			b.app.push(FocusEvent{ww.w, false})
		}
		b.kbFocus, b.repeatCode = nil, 0
	}
	k.OnModifiers = func(_, dep, lat, loc, group uint32) {
		if b.xstate == nil {
			return
		}
		b.xstate.UpdateMask(dep, lat, loc, group)
		b.mods = 0
		for _, m := range []struct {
			names []string
			mod   Mods
		}{
			{[]string{"Shift"}, ModShift}, {[]string{"Control"}, ModCtrl},
			{[]string{"Alt", "Mod1"}, ModAlt}, {[]string{"Super", "Mod4"}, ModSuper},
			{[]string{"Lock"}, ModCapsLock}, {[]string{"NumLock", "Mod2"}, ModNumLock},
		} {
			for _, n := range m.names {
				if b.keymap.ModIndex(n) >= 0 {
					if b.xstate.ModActive(n) {
						b.mods |= m.mod
					}
					break
				}
			}
		}
	}
	k.OnRepeatInfo = func(rate, delay int32) { b.repeatRate, b.repeatDelay = rate, delay }
	k.OnKey = func(_, _, key, state uint32) {
		ww := b.kbFocus
		if ww == nil {
			return
		}
		code := key + 8
		pressed := state == wayland.KeyPressed
		b.keyEvent(ww, code, pressed, false)
		if pressed && b.keymap != nil && b.keymap.Repeats(code) && b.repeatRate > 0 {
			b.repeatCode = code
			b.repeatNext = time.Now().Add(time.Duration(b.repeatDelay) * time.Millisecond)
		} else if !pressed && code == b.repeatCode {
			b.repeatCode = 0
		}
	}
}

func (b *wlBackend) keyEvent(ww *wlWindow, code uint32, pressed, repeat bool) {
	key := KeyUnknown
	if b.keymap != nil {
		if syms := b.keymap.KeySyms(code, 0, b.xstate.Group()); len(syms) > 0 {
			key = keyFromKeysym(syms[0])
		}
	}
	b.app.push(KeyEvent{Window: ww.w, Key: key, Code: code - 8, Pressed: pressed, Repeat: repeat, Mods: b.mods})
	if pressed && b.xstate != nil {
		if t := b.xstate.Text(code); t != "" && printable(t) {
			b.app.push(TextEvent{ww.w, t})
		}
	}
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

func (b *wlBackend) setupPointer(p *wayland.Pointer) {
	p.OnEnter = func(serial, surf uint32, x, y wayland.Fixed) {
		ww := b.windows[surf]
		if ww == nil {
			return
		}
		b.ptrFocus, b.enterSerial = ww, serial
		b.ptrX, b.ptrY = x.Float(), y.Float()
		b.applyCursor()
		b.app.push(PointerEvent{ww.w, PointerEnter, b.ptrX, b.ptrY, b.mods})
	}
	p.OnLeave = func(_, surf uint32) {
		if ww := b.windows[surf]; ww != nil {
			b.app.push(PointerEvent{ww.w, PointerLeave, b.ptrX, b.ptrY, b.mods})
		}
		b.ptrFocus = nil
	}
	p.OnMotion = func(_ uint32, x, y wayland.Fixed) {
		b.ptrX, b.ptrY = x.Float(), y.Float()
		if ww := b.ptrFocus; ww != nil {
			b.app.push(PointerEvent{ww.w, PointerMove, b.ptrX, b.ptrY, b.mods})
		}
	}
	p.OnButton = func(serial, _, button, state uint32) {
		ww := b.ptrFocus
		if ww == nil {
			return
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
		b.app.push(ButtonEvent{ww.w, btn, state == wayland.ButtonPressed, b.ptrX, b.ptrY, b.mods})
	}
	p.OnAxis = func(_, axis uint32, v wayland.Fixed) {
		if axis > 1 {
			return
		}
		b.scroll.value[axis] += v.Float()
		b.scroll.any = true
		if p.Version() < 5 {
			b.flushScroll()
		}
	}
	p.OnAxisSource = func(src uint32) { b.scroll.source = src }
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

// flushScroll turns the axis events of one pointer frame into a
// ScrollEvent.
func (b *wlBackend) flushScroll() {
	s := b.scroll
	b.scroll = scrollAccum{}
	ww := b.ptrFocus
	if !s.any || ww == nil {
		return
	}
	var d [2]float64
	for i := 0; i < 2; i++ {
		if s.hasSteps[i] {
			d[i] = s.steps[i]
		} else {
			d[i] = s.value[i] / 10 // compositors send about 10 units per line
		}
	}
	if d[0] == 0 && d[1] == 0 {
		return
	}
	precise := s.source == wayland.AxisSourceFinger || s.source == wayland.AxisSourceContinuous
	b.app.push(ScrollEvent{ww.w, d[1], d[0], precise, b.ptrX, b.ptrY, b.mods})
}

var cursorShapes = [...]uint32{
	CursorDefault: wayland.CursorDefault, CursorText: wayland.CursorText,
	CursorPointer: wayland.CursorPointer, CursorCrosshair: wayland.CursorCrosshair,
	CursorMove: wayland.CursorMove, CursorWait: wayland.CursorWait,
	CursorNotAllowed: wayland.CursorNotAllowed, CursorResizeEW: wayland.CursorEWResize,
	CursorResizeNS: wayland.CursorNSResize, CursorResizeNESW: wayland.CursorNESWResize,
	CursorResizeNWSE: wayland.CursorNWSEResize,
}

func (b *wlBackend) applyCursor() {
	ww := b.ptrFocus
	if ww == nil || b.pointer == nil {
		return
	}
	if ww.cursor == CursorHidden {
		b.pointer.SetCursor(b.enterSerial, nil, 0, 0)
		return
	}
	if b.cursorDev != nil && int(ww.cursor) < len(cursorShapes) {
		b.cursorDev.SetShape(b.enterSerial, cursorShapes[ww.cursor])
		return
	}
	b.fallbackCursor(ww)
}

// fallbackCursor draws a plain arrow when the compositor cannot draw
// named cursors for us.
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
