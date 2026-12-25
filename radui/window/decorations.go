package window

// Decorations (#278): the title bar and border around the content, who draws
// them (the desktop, this package for it, or the app), and a window without
// any. The backends say with setSystemTitleBar whether the desktop has a title
// bar for the window; customTitle, whether the app has to draw one, follows.

// decorationsBackend is implemented by backends that can take a top-level
// window's decorations away. decorationsChanged is called when
// Window.undecorated has changed; it calls setSystemTitleBar itself.
type decorationsBackend interface {
	decorationsChanged()
}

// bareBackend is implemented by backends with windows that never have
// decorations: macOS, for its sheets.
type bareBackend interface {
	neverDecorated() bool
}

func (w *Window) neverDecorated() bool {
	b, ok := w.be.(bareBackend)
	return ok && b.neverDecorated()
}

// TitleBarEvent reports that the app has to draw the title bar from now on,
// or no longer: Window.CustomTitleBar has changed. That happens with
// SetDecorated and, in a window with Options.PreferSystemTitleBar, when the
// desktop takes the title bar over or gives it up. Package widget's TitleBar
// follows it.
//
// Experimental: new in 0.6.
type TitleBarEvent struct {
	// Window is the window the event concerns; Custom is what its
	// CustomTitleBar has changed to. After several changes in one go only
	// the last event tells how it is now.
	Window *Window
	Custom bool
}

// Target returns the window the event is for (Event).
func (e TitleBarEvent) Target() *Window { return e.Window }

// SetDecorated takes the window's title bar and border away, or puts them
// back, while it is open; Options.Undecorated opens it without. Without
// decorations nobody draws a title bar, so CustomTitleBar is false, and the
// window has no edges to resize it by; what the desktop itself has for moving
// and resizing, such as dragging with the Super key held, still works.
//
// The content of a floating window keeps its size. In a maximized or tiled
// window it takes the title bar's room.
//
// It reports whether the platform can do it, which all of them can. False is
// for a popup, a closed window and a macOS sheet (Options.Sheet), which never
// has any. A Wayland compositor or a window manager on X11 may ignore the
// request. On macOS the window keeps its shadow and its round corners, and
// can still be resized at its edges; Windows 11 may round the corners.
//
// Experimental: new in 0.6.
func (w *Window) SetDecorated(on bool) bool {
	if w.closed || w.parent != nil || w.neverDecorated() {
		return false
	}
	b, ok := w.be.(decorationsBackend)
	if !ok {
		return false
	}
	if on == w.undecorated {
		w.undecorated = !on
		b.decorationsChanged()
	}
	return true
}

// Decorated reports whether the window is to have a title bar and border:
// what Options.Undecorated or the last SetDecorated said. It is false for a
// popup and a macOS sheet.
//
// Experimental: new in 0.6.
func (w *Window) Decorated() bool {
	return !w.undecorated && w.parent == nil && !w.neverDecorated()
}

// appTitleBar reports whether the app draws the title bar of a window for
// which the desktop has one (system) or hasn't.
func (w *Window) appTitleBar(system bool) bool {
	return w.customOption && !w.undecorated && !(w.preferSystem && system)
}

// setSystemTitleBar takes in whether the desktop, or this package for it, has
// a title bar for the window. It sends no event before NewWindow has returned.
func (w *Window) setSystemTitleBar(system bool) {
	custom := w.appTitleBar(system)
	if custom == w.customTitle {
		return
	}
	w.titleMu.Lock()
	w.customTitle = custom
	w.titleMu.Unlock()
	if w.be != nil {
		w.app.push(TitleBarEvent{w, custom})
	}
}
