package window

// SetKeepRunning makes Running report true while the app has no open
// window (on), as long as its connection works and Close has not been
// called, or only while a window is open (off, the default). A loop
// over Running then keeps waiting for events after the last window has
// closed: what macOS apps do, and what an app with a tray icon does on
// every platform. Such an app ends its loop itself: on a QuitEvent, a
// tray menu's Quit item, or its own condition.
//
// Experimental: new in 2.1.
func (a *App) SetKeepRunning(on bool) { a.keep.Store(on) }

// KeepRunning reports what SetKeepRunning last set.
//
// Experimental: new in 2.1.
func (a *App) KeepRunning() bool { return a.keep.Load() }

// ReopenEvent means the user asked the running app to come forward:
// on macOS, a click on its Dock icon, or opening it again from the
// Finder or Launchpad (applicationShouldHandleReopen:hasVisibleWindows:).
// Visible reports whether AppKit counts any of the app's windows as
// visible; when none is, an app that keeps running with no windows
// (SetKeepRunning) usually opens its main window again, and an app with
// hidden windows shows one (Window.Activate). AppKit also brings back a
// minimized window by itself. Other platforms do not send it: there a
// second launch is a new process (see radlib's app/instance). Target is
// nil.
//
// Experimental: new in 2.1. Not yet run on a Mac.
type ReopenEvent struct {
	Visible bool
}

// Target returns nil: the event concerns the app, not one window.
func (ReopenEvent) Target() *Window { return nil }

// QuitEvent means the user chose Quit in the app menu (macOS, Command-Q
// included), with or without a window open. Every open window gets a
// CloseEvent just before it, as before this event existed, so an app
// that ends when its last window closes needs nothing more; an app that
// keeps running with no windows (SetKeepRunning) ends its loop once
// those windows have closed, or stays when one refused to close (an
// unsaved document the user went back to). Other platforms have no app
// menu and do not send it. Target is nil.
//
// Quit from the Dock icon's menu, and the system's quit at log out, go
// through -[NSApplication terminate:], which ends the process at once,
// without this event; that is unchanged.
//
// Experimental: new in 2.1. Not yet run on a Mac.
type QuitEvent struct{}

// Target returns nil: the event concerns the app, not one window.
func (QuitEvent) Target() *Window { return nil }
