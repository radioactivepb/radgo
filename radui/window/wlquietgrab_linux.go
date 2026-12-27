//go:build linux

package window

// Quiet grabs keep Mutter from ending the app (#577).
//
// Mutter dismisses only the popups that have a grab when the user clicks
// outside the app. A popup without one over a menu, such as the suggestions
// of a field in a popover, is left on a surface that has gone, and Mutter
// ends the connection for that before the app can hear of it. So such a popup
// asks for a grab of its own there, and Mutter closes the newest first.
//
// A grab moves the keyboard to the popup, which the app didn't ask for. Keys,
// focus and text input therefore stay with the window that had them: the
// nearest one below without a quiet grab (keysTo).
//
// A grab must be over the newest one, so opening a popup closes those with a
// quiet grab that it isn't over. A popup gets no quiet grab where it would
// have to close a menu the app asked for, nor, when it is Passive, where it
// would have to close anything: a tooltip isn't worth that, and goes when the
// pointer leaves the menu on its way out of the app.

// quietGrab is what a popup knows of its quiet grab.
type quietGrab struct {
	on      bool     // the popup has asked for one
	serials []uint32 // still to try if Mutter refuses it
	o       PopupOptions
}

// wantQuiet reports whether ww, about to open, needs a quiet grab.
func (ww *wlWindow) wantQuiet(o PopupOptions) bool {
	b := ww.b
	if !b.mutter || o.Grab || !ww.parent.grabbed || b.seat == nil || b.dragging() {
		return false
	}
	for _, x := range b.windows {
		if x.grabbed && !x.dismissed && !ww.under(x) && (o.Passive || !x.quiet.on) {
			return false
		}
	}
	return true
}

// quietSerials returns the serials Mutter may take for a grab, the likeliest
// first. It takes that of a key while it is down and that of the last key
// release, but forgets both when the keyboard moves (up to version 46 also
// between windows of one app), and that of the last button press.
func (b *wlBackend) quietSerials() (s []uint32) {
	if b.quietSerial != 0 {
		s = append(s, b.quietSerial)
	}
	if b.pressSerial != 0 && b.pressSerial != b.quietSerial {
		s = append(s, b.pressSerial)
	}
	return s
}

// quietRefused opens ww again when Mutter refused its quiet grab: with the
// next serial, or else without a grab. It reports false when the popup was
// dismissed for another reason.
func (ww *wlWindow) quietRefused() bool {
	q := &ww.quiet
	if !q.on || ww.configured {
		return false
	}
	ww.popup.Destroy()
	ww.xsurf.Destroy()
	ww.popup, ww.xsurf = nil, nil
	q.on, ww.grabbed = false, false
	if err := ww.openPopup(q.o, 0); err != nil {
		ww.b.app.fail(err)
	}
	return true
}

// keysTo returns the window that gets the keys when ww has the keyboard.
func (ww *wlWindow) keysTo() *wlWindow {
	for ww.quiet.on {
		ww = ww.parent
	}
	return ww
}

// keysMayStay reports whether the keyboard's leave from surf may only be on
// its way between a window and a popup with a quiet grab over it.
func (b *wlBackend) keysMayStay(surf uint32) bool {
	if b.kbFocus == nil || surf != b.kbSurface {
		return false
	}
	if b.kbFocus.surface.ID() != surf {
		return true // it was with the popup
	}
	for _, x := range b.windows {
		if x.quiet.on && x.keysTo() == b.kbFocus {
			return true
		}
	}
	return false
}

// keysLeft reports the loss of the keyboard that keysMayStay put off, if it
// hasn't come back.
func (b *wlBackend) keysLeft() {
	if b.kbLeaving {
		b.keyboardGone(b.kbFocus)
	}
}
