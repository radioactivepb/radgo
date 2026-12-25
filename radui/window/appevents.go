package window

// SetKeepRunning makes Running report true while the app has no open
// window (on), as long as its connection works and Close has not been
// called, or only while a window is open (off, the default). A loop
// over Running then keeps waiting for events after the last window has
// closed: what macOS apps do, and what an app with a tray icon does on
// every platform. Such an app ends its loop itself: on a QuitEvent, a
// tray menu's Quit item, or its own condition. On macOS and Windows a
// log out waits for it to end, so it should end on a QuitEvent with no
// window open too, and not only hide its windows (see QuitEvent).
func (a *App) SetKeepRunning(on bool) { a.keep.Store(on) }

// KeepRunning reports what SetKeepRunning last set.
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
type ReopenEvent struct {
	Visible bool
}

// Target returns nil: the event concerns the app, not one window.
func (ReopenEvent) Target() *Window { return nil }

// QuitEvent means the user or the system asked the app to quit. macOS
// sends it for Quit in the app menu (Command-Q included), and from 0.6
// also for Quit in the Dock icon's menu, Command-Q in the app switcher,
// AppleScript's "quit app" and a log out, restart or shut down. Windows
// sends it, from 0.7, when the user signs out, restarts or shuts down,
// and when an installer asks the program to close (the Restart
// Manager). It comes with or without a window open. Every open window
// gets a CloseEvent just after it (a tool window closes with its
// owner), so an app that ends when its last window closes needs nothing
// more. An app that keeps running with no windows (SetKeepRunning) ends
// its loop once those windows have closed, or stays when one refused to
// close (an unsaved document the user went back to). Target is nil.
//
// The event does not end the process. The app does, so it can save
// first, and a log out, restart or shut down waits for it, within the
// limits below.
//
// On macOS the system gives up after its own time limit, so an app that
// stays open to ask the user may find the log out called off. While a
// native file dialog is open, the event comes after it has closed. In
// one case the process is still ended for the app: an app that shows no
// window and ignored the QuitEvent, or hid its windows on the
// CloseEvents, would hold up every log out. So, for a quit that did not
// come from the app menu: when the app has handled the event, still
// polls 10 seconds later, shows no window (Window.Visible) and has
// opened none since, the process ends at once, as before 0.6, and no
// deferred function runs. An app that needs longer to save does it
// without calling Poll or PollTimeout, or shows a window.
//
// Windows asks the program first and waits for the answer, which this
// package gives when the app polls again after the events. While it
// waits, Windows may show a screen that names the program, from which
// the user can end it anyway or call the sign-out off. So an app saves
// before its next Poll or PollTimeout. If it then still shows a window
// (Window.Visible), because it asks the user or did not close on the
// CloseEvent, the answer is no, and Windows shows that screen. If it
// shows none, the answer is yes and the app has 4 seconds to end. That
// is the time for the code that follows App.Close, and also for an app
// that ignored the event and polls on: Windows ends it then, and no
// deferred function runs. A forced shut down is answered yes at once,
// before the events, so the app cannot refuse it.
//
// An app gets the events only while it polls. One that has quit stays
// quit when another program then calls the sign-out off.
type QuitEvent struct{}

// Target returns nil: the event concerns the app, not one window.
func (QuitEvent) Target() *Window { return nil }

// pushQuit queues what the standard Quit item sends: the QuitEvent, then a
// CloseEvent for every window of wins but the tool windows. Those close
// with their owner; asked on their own they would close, and a dock's
// floating panels with them, even when the owner refuses to.
func (a *App) pushQuit(wins []*Window) {
	// The ask first: an OnClose that refuses then comes after it and
	// calls the quit off.
	a.push(QuitEvent{})
	for _, w := range wins {
		if !w.tool {
			a.push(CloseEvent{w})
		}
	}
}
