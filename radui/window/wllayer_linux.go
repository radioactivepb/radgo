//go:build linux

package window

import "git.radon.win/radon/radgo/radui/platform/wayland/staging"

// Layer surfaces on Wayland (Options.Layer, #661).
//
// The wl_surface has a zwlr_layer_surface_v1 where a window has its
// xdg_surface and xdg_toplevel (both nil here). The compositor draws no
// frame around it, and neither does this package.

// wlLayer is what a layer surface has in place of a toplevel.
type wlLayer struct {
	surf *staging.LayerSurface // nil while hidden
	// w and h are the size asked for, 0 where the surface fills the side.
	w, h int
}

func (b *wlBackend) hasLayers() bool { return b.layerShell != nil }

var wlLayers = map[Layer]uint32{
	LayerTop: staging.LayerTop, LayerOverlay: staging.LayerOverlay,
	LayerBottom: staging.LayerBottom, LayerBackground: staging.LayerBackground,
}

// makeLayer gives ww's surface the layer role. The caller commits and waits
// for the first configure (awaitRole).
func (ww *wlWindow) makeLayer() error {
	o, l := ww.w.layer, &ww.layer
	s, err := ww.b.layerShell.GetLayerSurface(ww.surface, nil, wlLayers[o.Layer], o.Namespace)
	if err != nil {
		return err
	}
	l.surf = s
	ww.mapped, ww.csd = false, false
	s.OnConfigure = func(serial, w, h uint32) {
		s.AckConfigure(serial)
		ww.pendW, ww.pendH = int(min(w, maxWindowSide)), int(min(h, maxWindowSide))
		ww.applyLayerConfigure()
	}
	s.OnClosed = ww.layerClosed
	s.SetSize(uint32(l.w), uint32(l.h))
	var edges uint32
	for e, bit := range map[LayerEdges]uint32{
		LayerEdgeTop: staging.LayerAnchorTop, LayerEdgeBottom: staging.LayerAnchorBottom,
		LayerEdgeLeft: staging.LayerAnchorLeft, LayerEdgeRight: staging.LayerAnchorRight,
	} {
		if o.Anchor&e != 0 {
			edges |= bit
		}
	}
	s.SetAnchor(edges)
	s.SetExclusiveZone(int32(o.ExclusiveZone))
	switch {
	case o.Keyboard == LayerKeyboardExclusive:
		s.SetKeyboardInteractivity(staging.LayerKeyboardExclusive)
	case o.Keyboard == LayerKeyboardOnDemand && s.Version() >= 4:
		s.SetKeyboardInteractivity(staging.LayerKeyboardOnDemand)
	}
	return nil
}

// layerClosed answers the compositor taking the surface off the screen, such
// as with its monitor: the window is then hidden, as with Hide, and the app
// may show it again. It runs in an event handler, so its popups are dismissed
// and left for the app to close: closing one waits for the compositor.
func (ww *wlWindow) layerClosed() {
	w := ww.w
	if w.be == nil { // newWindow waits for the first configure, and fails
		ww.layer.surf.Destroy()
		ww.layer.surf = nil
		return
	}
	for _, c := range ww.b.windows {
		// NewPopup is waiting for this one, over all others and not yet among
		// the children: it returns once the popup is dismissed.
		if c.popup != nil && !c.configured && c.under(ww) {
			c.dismissPopup()
			break
		}
	}
	for i := len(w.children) - 1; i >= 0; i-- {
		if c, ok := w.children[i].be.(*wlWindow); ok {
			c.dismissPopup()
		}
	}
	w.forgetHeld()
	w.UnlockPointer()
	w.hidden = true
	w.setSuspended(false)
	ww.hide()
	ww.b.app.push(CloseEvent{w})
}

// hasRole reports whether ww is a top-level window or a layer surface that is
// not hidden.
func (ww *wlWindow) hasRole() bool { return ww.top != nil || ww.layer.surf != nil }

func (ww *wlWindow) applyLayerConfigure() {
	w, l := ww.w, &ww.layer
	first := !ww.configured
	ww.configured = true
	nw, nh := ww.pendW, ww.pendH
	if nw == 0 { // the compositor leaves it to us
		nw = max(l.w, 1)
	}
	if nh == 0 {
		nh = max(l.h, 1)
	}
	nw, nh = ww.fitScale(nw, nh, w.scale)
	if nw != w.width || nh != w.height || first {
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, nw, nh, fw, fh})
	}
	w.wantFrame()
}

// awaitRole waits for the first configure of a new role, or for a layer
// surface to be closed instead (hasRole is then false), as when there is no
// monitor.
func (ww *wlWindow) awaitRole() error {
	for !ww.configured && ww.hasRole() {
		if err := ww.b.conn.Dispatch(); err != nil {
			return err
		}
	}
	return nil
}

// setLayerSize asks for another size; a configure answers with the size the
// surface then has.
func (ww *wlWindow) setLayerSize(width, height int) error {
	l := &ww.layer
	l.w, l.h = width, height
	if l.surf == nil {
		return nil // Show sends it
	}
	if err := l.surf.SetSize(uint32(width), uint32(height)); err != nil {
		return err
	}
	return ww.commitState()
}
