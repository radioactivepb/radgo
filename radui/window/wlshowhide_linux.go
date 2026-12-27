//go:build linux

package window

// Hide, Show, Activate, SetKeepAbove and RequestAttention on Wayland.
//
// Hide destroys the window's xdg_toplevel and xdg_surface and commits a
// null buffer, which unmaps the wl_surface but keeps it, with its
// buffers, scale objects and outputs. xdg-shell discards every
// attribute of an unmapped toplevel anyway (title, app ID, limits,
// state), so Show makes a new role object and sends them again, as
// NewWindow does, then waits for the first configure. Keeping the old
// role object and only attaching a null buffer would leave SetIcon,
// SetSizeLimits and the like committing an unmapped toplevel, which
// starts the initial configure sequence again behind the app's back.

func (ww *wlWindow) hide() {
	if !ww.hasRole() || ww.hidden {
		return
	}
	ww.letGo()
	ww.keepMax, ww.keepFull = ww.maximized, ww.fullscreen
	if ww.exported != nil {
		ww.exported.Destroy() // xdg-foreign exports a toplevel
		ww.exported = nil
	}
	if ww.deco != nil {
		ww.deco.Destroy() // before its toplevel, as xdg-decoration asks
		ww.deco = nil
	}
	if ww.dialog != nil {
		ww.dialog.Destroy() // before its toplevel, as xdg-dialog asks
		ww.dialog = nil
	}
	if ww.layer.surf != nil {
		ww.layer.surf.Destroy()
		ww.layer.surf = nil
	} else {
		ww.top.Destroy()
		ww.leaveSession() // after its toplevel
		ww.xsurf.Destroy()
		ww.top, ww.xsurf = nil, nil
	}
	// A new xdg_surface needs a surface with no buffer.
	ww.surface.Attach(nil, 0, 0)
	ww.surface.Commit()
	ww.hidden, ww.configured = true, false
	ww.maximized, ww.fullscreen, ww.tiled, ww.activated, ww.suspended = false, false, false, false, false
	// A frame callback of an unmapped surface may never come.
	ww.frameWait = false
	ww.frameGen++
	ww.remapped, ww.holdToken = false, ""
}

func (ww *wlWindow) show() {
	if !ww.hidden {
		return
	}
	b := ww.b
	ww.hidden = false
	resized, w, h := ww.sizeSet, ww.w.width, ww.w.height
	var err error
	if ww.w.layer != nil {
		err = ww.makeLayer()
	} else {
		ww.csd = b.decoMgr == nil
		err = ww.makeToplevel(ww.w.title)
	}
	if err != nil {
		b.app.fail(err)
		return
	}
	if ww.keepMax {
		ww.top.SetMaximized()
	}
	if ww.keepFull {
		ww.top.SetFullscreen(nil)
	}
	if len(ww.iconSrc) > 0 {
		_ = ww.setIcon(ww.iconSrc) // best effort, as on a new window
	}
	if err := ww.surface.Commit(); err != nil { // asks for the first configure
		b.app.fail(err)
		return
	}
	if err := ww.awaitRole(); err != nil {
		b.app.fail(err)
		return
	}
	if !ww.hasRole() {
		return // hidden again (layerClosed)
	}
	ww.afterShow(resized, w, h)
	ww.remapped = true
}

func (ww *wlWindow) activate(token string) bool {
	b := ww.b
	if b.activation == nil || !ww.hasRole() {
		return false
	}
	if token != "" {
		ww.sendActivate(token)
		return true
	}
	// Ask for a token for the app's own latest input. Without a serial
	// the compositor will most likely only mark the window urgent.
	return ww.requestToken(true)
}

// requestAttention activates the window with a token that names no
// input: compositors do not give the focus for it and show the window
// as wanting attention instead.
func (ww *wlWindow) requestAttention() bool {
	if ww.b.activation == nil || !ww.hasRole() {
		return false
	}
	return ww.requestToken(false)
}

// requestToken asks the compositor for an activation token, with the
// latest input event's serial and the focused surface when withInput
// is set, and activates the window with it when it comes. A request
// with input replaces a pending one without (RequestAttention, then
// Activate("")), whose token would only mark the window urgent.
func (ww *wlWindow) requestToken(withInput bool) bool {
	b := ww.b
	if ww.tokenReq != nil {
		if ww.tokenInput || !withInput {
			return true // one as good is on its way
		}
		ww.tokenReq.Destroy()
		ww.tokenReq = nil
	}
	t, err := b.activation.GetActivationToken()
	if err != nil {
		return false
	}
	if withInput {
		if b.seat != nil && b.serial != 0 {
			t.SetSerial(b.serial, b.seat)
		}
		if f := b.kbFocus; f != nil {
			if x := b.windows[b.kbSurface]; x != nil && x.keysTo() == f {
				f = x // a popup with a quiet grab has the keyboard
			}
			t.SetSurface(f.surface)
		}
	}
	if ww.appID != "" {
		t.SetAppID(ww.appID)
	}
	ww.tokenReq, ww.tokenInput = t, withInput
	t.OnDone = func(tok string) {
		ww.tokenReq = nil
		t.Destroy()
		if !ww.w.closed && !ww.hidden {
			ww.sendActivate(tok)
		}
	}
	return t.Commit() == nil
}

// sendActivate activates the window with token, or keeps the token
// until a window just shown again has a buffer: compositors activate
// mapped surfaces.
func (ww *wlWindow) sendActivate(token string) {
	if ww.remapped {
		ww.holdToken = token
		return
	}
	ww.b.activation.Activate(token, ww.surface)
}

// setKeepAbove reports false: Wayland has no protocol for it.
func (ww *wlWindow) setKeepAbove(bool) bool { return false }

// setShortcutCapture reports false: no menu bar takes keys first.
func (ww *wlWindow) setShortcutCapture(bool) bool { return false }
