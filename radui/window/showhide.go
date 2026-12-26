package window

// Hide takes a top-level window off the screen without closing it: it
// leaves the screen, the task bar and the window switcher, and keeps
// its size, its framebuffer and everything the app set on it, so Show
// brings it back as it was. Popups open on it are closed first. A
// hidden window still counts for App.Running, which is what an app that
// closes to the tray needs:
//
//	root.OnClose = func() bool {
//		root.Window().Hide() // the tray icon's menu calls Activate
//		return false
//	}
//
// While the window is hidden, FramePending is true, so loops that
// follow it (package widget's do) draw nothing until it is shown again;
// timers keep running. Hide does nothing for a hidden or closed window
// or a popup.
//
// Per platform: Wayland destroys the window's xdg_toplevel (Show makes
// a new one, with the same title, app ID, size limits, icon and
// maximized or fullscreen state); X11 withdraws the window (ICCCM
// 4.1.4) and remembers its _NET_WM_STATE; Windows uses SW_HIDE; macOS
// uses orderOut:.
//
// Windows it owns (Options.Owner) are hidden with it and shown again
// with it. Show on an owned window whose owner is hidden does nothing
// until the owner is shown.
func (w *Window) Hide() {
	if w.closed || w.parent != nil || w.be == nil {
		return
	}
	if w.hidden {
		w.hiddenByOwner = false // the app wants it hidden: it stays so
		return
	}
	w.hideOwned()
	w.forgetHeld()
	for len(w.children) > 0 { // topmost first
		w.children[len(w.children)-1].Close()
	}
	w.UnlockPointer()
	w.hidden = true
	w.hiddenByOwner = false
	w.setSuspended(false)
	w.be.hide()
}

// Show puts a window hidden with Hide back on the screen. It does not
// ask for the keyboard focus or raise the window over others; Activate
// does that (and shows a hidden window too). On Wayland it waits for
// the compositor to configure the window again, as NewWindow does, and
// a ResizeEvent follows, so the next frame is drawn in full. Show does
// nothing for a visible or closed window or a popup.
func (w *Window) Show() {
	if w.closed || w.parent != nil || !w.hidden || w.be == nil {
		return
	}
	if w.owner != nil && w.owner.hidden {
		w.hiddenByOwner = true // it comes back with its owner
		return
	}
	w.hidden = false
	w.be.show()
	w.wantFrame()
	w.showOwned()
}

// Visible reports whether the window is open and not hidden with Hide.
// A minimized window is visible in this sense: the user can bring it
// back from the task bar.
func (w *Window) Visible() bool { return !w.closed && !w.hidden }

// Activate shows the window if it is hidden, restores it if it is
// minimized, raises it and asks for the keyboard focus. Window managers
// guard against windows that take the focus while the user works in
// another app, so token says which user action this answers: the
// activation token a later launch of the app sent (instance.Message's
// ActivationToken, from XDG_ACTIVATION_TOKEN or DESKTOP_STARTUP_ID), or
// "" when the request comes from the app's own input, such as a click
// on its tray icon. The window manager may still refuse, or only mark
// the window as wanting attention; a FocusEvent reports the focus if it
// comes.
//
// It returns false when the request could not be made: a closed window,
// a popup, no backend, or a Wayland compositor without
// xdg-activation-v1.
//
// Per platform: Wayland uses xdg-activation-v1, with token, or else a
// token it asks the compositor for with the latest input event's
// serial, and holds it until a window just shown has its first frame;
// X11 sends _NET_ACTIVE_WINDOW with the time stamp in a
// DESKTOP_STARTUP_ID token (its "_TIME" part) or else of the latest key
// or button press; Windows restores a minimized window and calls
// SetForegroundWindow, whose result it returns (Windows refuses unless
// the app is in the foreground or was allowed to take it; token is not
// used); macOS calls activateIgnoringOtherApps: and
// makeKeyAndOrderFront: (token is not used).
func (w *Window) Activate(token string) bool {
	if w.closed || w.parent != nil || w.be == nil {
		return false
	}
	w.Show()
	if w.hidden { // owned, and its owner is hidden
		return false
	}
	return w.be.activate(token)
}

// SetKeepAbove asks the window manager to keep the window above other
// windows (on true) or to stack it normally again (on false), for mini
// players, timers and monitor widgets. It reports whether the platform
// can do it: X11 (_NET_WM_STATE_ABOVE, kept while the window is hidden),
// Windows (HWND_TOPMOST) and macOS (NSFloatingWindowLevel) can; Wayland
// has no protocol for it and returns false. It also returns false for a
// closed window or a popup.
func (w *Window) SetKeepAbove(on bool) bool {
	if w.closed || w.parent != nil || w.layer != nil || w.be == nil {
		return false
	}
	return w.be.setKeepAbove(on)
}
