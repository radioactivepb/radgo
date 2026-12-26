//go:build linux

package window

import (
	"cmp"
	"image"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Monitors, window size and icon on Wayland.
//
// Monitors are the wl_outputs, in the order the registry announced them,
// with their logical geometry from xdg-output (zxdg_output_manager_v1 v3)
// when the compositor has it. A window's monitor is the output its
// surface entered with the largest scale (the one updateScale follows),
// the lowest object id on a tie; Wayland does not say which output holds
// most of the window.
//
// SetSize commits a new size while the window floats. Compositors repeat
// the size of their last configure in later ones (on focus changes, for
// example) even after the client chose another size, so a configure
// whose size equals the one before it keeps the size SetSize set
// (keepSetSize); a new size from the compositor (an interactive resize,
// a state change) wins.

func sortedGlobals(gs map[uint32]wayland.Global) []wayland.Global {
	out := make([]wayland.Global, 0, len(gs))
	for _, g := range gs {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b wayland.Global) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func (b *wlBackend) bindOutput(g wayland.Global) {
	o := &wayland.Output{}
	if b.reg.Bind(g, 4, &o.Proxy, o) != nil {
		return
	}
	id := o.ID()
	b.outputs[id] = o
	b.outGlobals[g.Name] = id
	if b.xdgOutMgr != nil {
		if x, err := b.xdgOutMgr.GetXdgOutput(o); err == nil {
			b.xdgOutputs[id] = x
			if b.xdgOutMgr.Version() < 3 {
				x.OnDone = b.outputsChanged
			}
		}
	}
	o.OnDone = b.outputsChanged
}

// outputsChanged runs when an output's state is complete: scales and
// window monitors may have changed, and the list has.
func (b *wlBackend) outputsChanged() {
	for _, w := range b.windows {
		w.updateScale()
		w.updateMonitor()
	}
	if b.ready {
		b.app.push(MonitorEvent{})
	}
}

// globalRemoved drops an output that went away.
func (b *wlBackend) globalRemoved(name uint32) {
	id, ok := b.outGlobals[name]
	if !ok {
		return
	}
	delete(b.outGlobals, name)
	if x := b.xdgOutputs[id]; x != nil {
		x.Destroy()
		delete(b.xdgOutputs, id)
	}
	if o := b.outputs[id]; o != nil {
		o.Release()
		delete(b.outputs, id)
	}
	for _, w := range b.windows {
		delete(w.entered, id)
	}
	b.outputsChanged()
}

func (b *wlBackend) monitorList() []Monitor {
	ids := make([]uint32, 0, len(b.outGlobals))
	names := make([]uint32, 0, len(b.outGlobals))
	for n := range b.outGlobals {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		ids = append(ids, b.outGlobals[n])
	}
	ms := make([]Monitor, 0, len(ids))
	for _, id := range ids {
		if o := b.outputs[id]; o != nil && o.Info.Width > 0 && o.Info.Height > 0 {
			ms = append(ms, b.monitor(id))
		}
	}
	return ms
}

// monitor describes the output with object id id.
func (b *wlBackend) monitor(id uint32) Monitor {
	var xi *wayland.XdgOutputInfo
	if x := b.xdgOutputs[id]; x != nil {
		xi = &x.Info
	}
	return wlMonitor(b.outputs[id].Info, xi)
}

// wlMonitor makes a Monitor from an output's wl_output state and, when
// the compositor has xdg-output, its logical geometry.
func wlMonitor(o wayland.OutputInfo, x *wayland.XdgOutputInfo) Monitor {
	pw, ph := float64(o.Width), float64(o.Height) // mode, in pixels
	switch o.Transform {
	case wayland.Transform90, wayland.Transform270, wayland.TransformFlipped90, wayland.TransformFlipped270:
		pw, ph = ph, pw
	}
	m := Monitor{Name: o.Name, Scale: float64(max(o.Scale, 1))}
	if o.RefreshMilliHz > 0 {
		m.RefreshHz = float64(o.RefreshMilliHz) / 1000
	}
	if x != nil && x.Width > 0 && x.Height > 0 {
		m.Bounds = gfx.Rect{X: float64(x.X), Y: float64(x.Y), W: float64(x.Width), H: float64(x.Height)}
		if pw > 0 {
			// Fractional scales are multiples of 1/120 (fractional-scale-v1).
			m.Scale = math.Round(pw/float64(x.Width)*120) / 120
		}
		if m.Name == "" {
			m.Name = x.Name
		}
	} else {
		m.Bounds = gfx.Rect{X: float64(o.X), Y: float64(o.Y), W: math.Round(pw / m.Scale), H: math.Round(ph / m.Scale)}
	}
	if m.Name == "" {
		m.Name = o.Model
	}
	m.WorkArea = m.Bounds
	return m
}

// monitorID picks the window's output: the entered one with the largest
// scale, the lowest id on a tie; 0 for none.
func (ww *wlWindow) monitorID() uint32 {
	var best uint32
	var bestS int32
	for id := range ww.entered {
		o := ww.b.outputs[id]
		if o == nil {
			continue
		}
		if s := o.Info.Scale; best == 0 || s > bestS || s == bestS && id < best {
			best, bestS = id, s
		}
	}
	return best
}

// updateMonitor reports a change of the window's output.
func (ww *wlWindow) updateMonitor() {
	if !ww.hasRole() {
		return // popups follow their top-level
	}
	if id := ww.monitorID(); id != ww.mon {
		ww.mon = id
		if ww.b.ready {
			ww.b.app.push(MonitorEvent{ww.w})
		}
	}
}

func (ww *wlWindow) monitor() (Monitor, bool) {
	if ww.mon == 0 || ww.b.outputs[ww.mon] == nil {
		return Monitor{}, false
	}
	return ww.b.monitor(ww.mon), true
}

// keepSetSize reports whether the pending configure keeps the size
// SetSize set, and records the configure's size.
func (ww *wlWindow) keepSetSize() bool {
	keep := ww.sizeSet && !ww.maximized && !ww.fullscreen && !ww.tiled &&
		(ww.pendW == ww.cfgW && ww.pendH == ww.cfgH || !ww.resizing && ww.geoms.has(ww.pendW, ww.pendH))
	if !keep {
		ww.sizeSet = false
	}
	ww.cfgW, ww.cfgH = ww.pendW, ww.pendH
	return keep
}

// wlGeoms are the sizes of a toplevel's window geometry that the compositor may
// still have for the present one: that of the last frame, and those before it
// until the compositor has seen what replaced them. When it gives the window
// the focus, say, it sends that size along, and SetSize may have asked for
// another one by then.
type wlGeoms struct {
	shown  [2]int
	old    [][2]int
	margin int // around the geometry in that frame
	title  int // the title bar in it
}

func (g *wlGeoms) has(w, h int) bool {
	s := [2]int{w, h}
	return w > 0 && h > 0 && (s == g.shown || slices.Contains(g.old, s))
}

// geomShown notes the geometry of the frame that was just committed.
func (ww *wlWindow) geomShown() {
	g := &ww.geoms
	g.margin = ww.marginW()
	if t := ww.titleH(); t != g.title {
		g.title = t
		ww.popupsMoved()
	}
	now := [2]int{ww.w.width, ww.w.height + ww.titleH()}
	if now == g.shown {
		return
	}
	old := g.shown
	g.shown = now
	if old == [2]int{} {
		return
	}
	cb, err := ww.b.conn.Sync()
	if err != nil {
		return
	}
	g.old = append(g.old, old)
	cb.OnDone = func(uint32) { g.old = g.old[1:] }
}

func (ww *wlWindow) setSize(width, height int) error {
	if ww.w.layer != nil {
		return ww.setLayerSize(width, height)
	}
	width, height = ww.fitScale(width, height, ww.w.scale) // #330
	if ww.hidden {
		// Kept for Show, whose first configure usually leaves the
		// size to the client.
		ww.sizeSet = true
		ww.place.floatW, ww.place.floatH = width, height // if it comes back maximized
		w := ww.w
		if width != w.width || height != w.height {
			w.width, w.height = width, height
			fw, fh := w.FramebufferSize()
			ww.b.app.push(ResizeEvent{w, width, height, fw, fh})
		}
		return nil
	}
	if ww.top == nil || ww.maximized || ww.fullscreen || ww.tiled {
		return nil // xdg-shell: the compositor's size holds in these states
	}
	w := ww.w
	ww.sizeSet = true
	if width == w.width && height == w.height {
		return nil
	}
	w.width, w.height = width, height
	fw, fh := w.FramebufferSize()
	ww.b.app.push(ResizeEvent{w, width, height, fw, fh})
	w.wantFrame()
	return ww.sendGeometry(width, height)
}

func (ww *wlWindow) setSizeLimits(minW, minH, maxW, maxH int) error {
	ww.minW, ww.minH, ww.maxW, ww.maxH = minW, minH, maxW, maxH
	if ww.top == nil {
		return nil // hidden: Show sends them
	}
	if minW == 0 && minH == 0 && !ww.csd {
		ww.top.SetMinSize(0, 0)
	}
	ww.sendMinSize()
	if maxW == 0 && maxH == 0 {
		ww.top.SetMaxSize(0, 0)
	}
	ww.sendMaxSize()
	return ww.commitState()
}

// sendMaxSize sends the maximum size as window geometry (title bar
// included); 0 is no limit in that direction.
func (ww *wlWindow) sendMaxSize() {
	if ww.maxW > 0 || ww.maxH > 0 {
		mh := ww.maxH
		if mh > 0 {
			mh += ww.titleH()
		}
		ww.top.SetMaxSize(int32(ww.maxW), int32(mh))
	}
}

func (ww *wlWindow) setIcon(icons []*image.NRGBA) error {
	b := ww.b
	if b.iconMgr == nil {
		return ErrIconUnsupported
	}
	ww.iconSrc = icons // for Show
	if ww.top == nil {
		return nil
	}
	if len(icons) == 0 {
		if err := b.iconMgr.SetIcon(ww.top, nil); err != nil {
			return err
		}
		ww.freeIcons()
		return ww.commitState()
	}
	icon, err := b.iconMgr.CreateIcon()
	if err != nil {
		return err
	}
	var imgs []*wayland.ShmImage
	fail := func(err error) error {
		icon.Destroy()
		for _, im := range imgs {
			im.Destroy()
		}
		return err
	}
	for _, src := range icons {
		im, err := wayland.NewShmImage(b.shm, premultiplied(src))
		if err != nil {
			return fail(err)
		}
		imgs = append(imgs, im)
		if err := icon.AddBuffer(im.Buffer, 1); err != nil {
			return fail(err)
		}
	}
	if err := b.iconMgr.SetIcon(ww.top, icon); err != nil {
		return fail(err)
	}
	icon.Destroy() // the toplevel keeps the icon
	ww.freeIcons()
	ww.icons = imgs
	return ww.commitState() // set_icon applies on the next commit
}

// freeIcons destroys the buffers of the icon set before. The compositor
// has its own copy of an icon once it is set.
func (ww *wlWindow) freeIcons() {
	for _, im := range ww.icons {
		im.Destroy()
	}
	ww.icons = nil
}
