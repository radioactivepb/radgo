package window

// Windows that show what is behind them (#279): whether they do, which can
// change while they are open, and the desktop's blur.

// effectsBackend is a windowBackend that tells the desktop about them. A
// backend without it, X11's, shows nothing through any window.
type effectsBackend interface {
	// blurChanged is called when Window.blur has changed, and at each
	// SetBlur. It reports whether the desktop can blur now.
	blurChanged() bool
	// translucentChanged is called when Window.translucent or
	// Window.opaque has changed.
	translucentChanged()
}

// SetTranslucent says from the next frame on whether what is behind the
// window is to show through where the app leaves the background partly
// transparent. It is Options.Translucent for a window that is open, for an
// app whose opacity is a setting or changes with the focus.
//
// After SetTranslucent(false) the desktop is told that the window is opaque:
// it needn't draw what is behind it. Pixels that are partly transparent all
// the same then come out wrong, so draw the next frame without any. An app
// that never calls SetTranslucent and leaves Options.Translucent off has its
// pixels looked at instead, where the CPU draws them: the desktop is told so
// while all of them are opaque. That costs a little for each frame, which
// SetTranslucent saves.
//
// On macOS a translucent window has no shadow unless it is blurred, as
// macOS would keep showing the shadow of what was drawn before.
//
// It reports whether the platform can show what is behind a window, so that
// an app can draw a solid background where it can't. On X11 it does nothing
// and returns false. So it does for a popup, which is always translucent
// where the platform can, and for a closed window.
//
// Experimental: new in 0.6.
func (w *Window) SetTranslucent(on bool) bool {
	b, ok := w.be.(effectsBackend)
	if !ok || w.closed || w.parent != nil {
		return false
	}
	if on != w.translucent || on == w.opaque {
		w.translucent, w.opaque = on, !on
		b.translucentChanged()
	}
	return true
}

// Translucent reports whether what is behind the window shows through where
// the app leaves the background partly transparent: what Options.Translucent
// or the last SetTranslucent said, and true for a popup. It is always false
// on X11, where nothing shows through.
//
// Experimental: new in 0.6.
func (w *Window) Translucent() bool {
	_, ok := w.be.(effectsBackend)
	return ok && w.translucent
}

// SetBlur asks the desktop to blur what is behind the window, from the next
// frame on, or to stop. It shows where the app leaves the content partly
// transparent, so the window should be translucent (Options.Translucent,
// SetTranslucent).
//
// It reports whether the desktop can blur now. A desktop may turn its blur
// off and on, such as with KDE's Blur effect or to save power: the window
// remembers what was asked for and is blurred whenever the desktop does it.
// How strong the blur is, and whether it tints, is the desktop's choice.
//
// On Wayland it needs ext-background-effect-v1 or KDE's own protocol. macOS
// uses its material for the area under a window (NSVisualEffectView), also
// while the window is inactive; the user can turn it off with Reduce
// transparency. Windows uses acrylic, from Windows 11 22H2 on: it reaches
// under the system's title bar too, Windows shows a plain colour instead
// while the window is inactive or battery saver is on, and the user can turn
// it off with Transparency effects. On macOS and Windows it needs a
// translucent window. On X11 and older systems, for a popup and for a closed
// window, it does nothing and returns false.
//
// Experimental: new in 0.6.
func (w *Window) SetBlur(on bool) bool {
	if w.closed || w.parent != nil {
		return false
	}
	b, ok := w.be.(effectsBackend)
	if !ok {
		return false
	}
	w.blur = on
	return b.blurChanged()
}
