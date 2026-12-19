package window

// RequestAttention asks the desktop to draw the user's eye to the
// window without taking the keyboard focus from the app they work in:
// for a new chat message or a finished job while the window is in the
// background. The desktop shows it in its own way (a highlighted or
// flashing task bar button, a bouncing dock icon) and usually stops
// once the user switches to the window. Asking again while a request
// stands does no harm.
//
// It returns false when the request could not be made: a closed or
// hidden window, a popup, no backend, or a Wayland compositor without
// xdg-activation-v1.
//
// Per platform: X11 adds _NET_WM_STATE_DEMANDS_ATTENTION (EWMH), which
// window managers clear when the window gets the focus, and sets the
// ICCCM UrgencyHint in WM_HINTS, which the window clears itself when it
// gets the focus; Wayland asks
// xdg-activation-v1 for a token with no input serial and activates the
// window with it, which compositors (KWin, Mutter, sway and others) do
// not let take the focus and show as a request for attention instead,
// though a compositor that grants such tokens activates the window;
// Windows flashes the task bar button until the window comes to the
// foreground (FlashWindowEx), and does nothing for the foreground
// window; macOS bounces the dock icon once
// (requestUserAttention: with NSInformationalRequest) when the app is
// not active, and does nothing when it is.
func (w *Window) RequestAttention() bool {
	if w.closed || w.hidden || w.parent != nil || w.be == nil {
		return false
	}
	return w.be.requestAttention()
}
