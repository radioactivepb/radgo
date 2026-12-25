//go:build darwin

package window

import (
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// The application delegate. AppKit asks NSApp's delegate before it
// handles a reopen (a click on the Dock icon, or opening the running
// app again from the Finder); with no delegate the app never hears of
// it. The delegate is an object of a class whose methods are radlib's
// stub (platform/darwin DefineClass), so AppKit's call is recorded, not
// run in Go, and drainStub's Dispatch hands it to appDelegate.take,
// which queues a ReopenEvent. The class implements no other delegate
// method, so AppKit keeps its defaults for the rest (the app does not
// quit when its last window closes). The object also takes the quit
// Apple event (cocoaquit_darwin.go), and observes the notifications of
// an appearance change, of changes to the app's windows, and of a
// window's occlusion (cocoasuspend_darwin.go).

const (
	appDelegateClass = "RaduiAppDelegate"
	selReopen        = "applicationShouldHandleReopen:hasVisibleWindows:"
	selLook          = "raduiLookChanged:"   // our own: the notifications of observeLook
	selWindow        = "raduiWindowChanged:" // our own: the notifications of observeWindow
)

var appDelegateMethods = []darwin.Method{
	{Sel: selReopen, Types: "B@:@B"}, // BOOL (NSApplication *, BOOL), as dnd_darwin.go spells BOOL
	{Sel: selLook, Types: "v@:@"},    // void (NSNotification *)
	{Sel: selOcclusion, Types: "v@:@"},
	{Sel: selWindow, Types: "v@:@"},  // void (NSNotification *)
	{Sel: selRefresh, Types: "v@:@"}, // void (CADisplayLink *)
	{Sel: selQuit, Types: "v@:@@"},   // void (NSAppleEventDescriptor *event, *reply)
}

// appDelegate is NSApp's delegate while the backend runs. NSApp is one
// per process but the delegate is per App (per backend): a second App
// in the same process would replace the first's delegate, and closing
// either takes the delegate down, so only the last App opened gets
// ReopenEvents and the QuitEvents of the quit Apple event. RunApp, and
// apps in general, make one App.
type appDelegate struct {
	obj     darwin.ID // retained: NSApp holds its delegate weakly
	reopen  darwin.SEL
	look    darwin.SEL
	window  darwin.SEL
	refresh darwin.SEL // of the windows' display links (cocoaclock_darwin.go)
	remove  func()     // unregisters take

	quitSel   darwin.SEL // set while our quit handler is installed
	quit      quitWait
	quitTimer *time.Timer // wakes the poll when quit's grace time is over
}

// setAppDelegate makes and installs the delegate. It must run before
// finishLaunching. Without the class (the runtime refused it) the app
// runs as before, with no ReopenEvent.
func (b *cocoaBackend) setAppDelegate() {
	cls, err := darwin.DefineClass(appDelegateClass, "NSObject", []string{"NSApplicationDelegate"}, appDelegateMethods)
	if err != nil {
		return
	}
	// YES: AppKit also does its own work, bringing back a minimized
	// window when none is visible.
	if darwin.SetReply(selReopen, darwin.Reply{R0: 1, Record: true}) != nil {
		return
	}
	d := &b.delegate
	d.obj = cls.Send("alloc").Send("init")
	d.reopen, d.refresh = darwin.Sel(selReopen), darwin.Sel(selRefresh)
	d.remove = darwin.HandleRecorded(func(c darwin.Call) bool { return b.takeAppCall(c) })
	b.nsapp.Send("setDelegate:", d.obj)
	if darwin.SetReply(selWindow, darwin.Reply{Record: true}) == nil {
		d.window = darwin.Sel(selWindow)
	}
	b.observeLook()
	b.observeOcclusion() // cocoasuspend_darwin.go
}

// windowNotes are the changes that can come without an event, such as
// from another program through Accessibility (#375). A move is not one:
// ScreenPosition asks AppKit.
var windowNotes = []string{
	"NSWindowDidResizeNotification",
	"NSWindowDidChangeBackingPropertiesNotification",
	"NSWindowDidChangeScreenNotification",
	"NSWindowDidMiniaturizeNotification",
	"NSWindowDidDeminiaturizeNotification",
	"NSWindowDidEnterFullScreenNotification",
	"NSWindowDidExitFullScreenNotification",
	"NSWindowDidBecomeKeyNotification",
	"NSWindowDidResignKeyNotification",
}

// observeWindow has the delegate told when the size or state of win
// changes. The recorded call only ends the wait in nextEventMatchingMask
// (NotifyRecorded): pollState then reads what is new.
func (b *cocoaBackend) observeWindow(win darwin.ID) {
	d := &b.delegate
	if d.obj == 0 || d.window == 0 {
		return
	}
	nc := darwin.Class("NSNotificationCenter").Send("defaultCenter")
	for _, name := range windowNotes {
		if n := darwin.Global(name); n != 0 {
			nc.Send("addObserver:selector:name:object:", d.obj, d.window, n, win)
		}
	}
}

// unobserveWindow ends observeWindow: another window may get win's address.
func (b *cocoaBackend) unobserveWindow(win darwin.ID) {
	if d := &b.delegate; d.obj != 0 {
		darwin.Class("NSNotificationCenter").Send("defaultCenter").Send("removeObserver:name:object:", d.obj, darwin.ID(0), win)
	}
}

// observeLook has the delegate told when the user changes light and dark,
// the accent colour, contrast or motion in System Settings. Recording the
// call also ends the wait in nextEventMatchingMask (NotifyRecorded).
func (b *cocoaBackend) observeLook() {
	d := &b.delegate
	if darwin.SetReply(selLook, darwin.Reply{Record: true}) != nil {
		return
	}
	d.look = darwin.Sel(selLook)
	// Light and dark: sent to every process. Without "deliver
	// immediately" AppKit holds it back while another app is active, as
	// System Settings is at that moment.
	const deliverImmediately = 4
	centers := lookCenters()
	centers[0].Send("addObserver:selector:name:object:suspensionBehavior:", d.obj, d.look,
		darwin.String("AppleInterfaceThemeChangedNotification"), darwin.ID(0), deliverImmediately)
	// The accent colour, and again light and dark once AppKit has
	// changed its own colours; and Increase contrast and Reduce motion.
	for i, name := range []string{"NSSystemColorsDidChangeNotification", "NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification"} {
		if n := darwin.Global(name); n != 0 {
			centers[i+1].Send("addObserver:selector:name:object:", d.obj, d.look, n, darwin.ID(0))
		}
	}
}

// lookCenters are the notification centers observeLook uses.
func lookCenters() [3]darwin.ID {
	return [3]darwin.ID{
		darwin.Class("NSDistributedNotificationCenter").Send("defaultCenter"),
		darwin.Class("NSNotificationCenter").Send("defaultCenter"),
		darwin.Class("NSWorkspace").Send("sharedWorkspace").Send("notificationCenter"),
	}
}

// takeAppCall turns a recorded call to the delegate into an event. It
// reports whether the call was the delegate's.
func (b *cocoaBackend) takeAppCall(c darwin.Call) bool {
	d := &b.delegate
	if d.obj == 0 || c.Self != d.obj {
		return false
	}
	switch {
	case c.Sel == d.reopen:
		// Ints: self, _cmd, the NSApplication, hasVisibleWindows.
		b.app.push(reopenFromCall(c.Ints))
	case c.Sel == d.quitSel:
		b.takeQuit() // cocoaquit_darwin.go
	case c.Sel == d.look && b.desk != nil:
		b.desk.refresh()
	case c.Sel == d.refresh:
		for _, cw := range b.windows {
			if l := cw.clock.link; l != 0 && uintptr(l) == c.Ints[2] {
				cw.clock.tick()
			}
		}
	}
	return true
}

// reopenFromCall reads the event from the recorded integer arguments.
func reopenFromCall(ints [8]uintptr) ReopenEvent {
	return ReopenEvent{Visible: ints[3]&0xff != 0}
}

// closeAppDelegate takes the delegate down; part of close.
func (b *cocoaBackend) closeAppDelegate() {
	d := &b.delegate
	if d.obj == 0 {
		return
	}
	if d.remove != nil {
		d.remove()
	}
	b.closeQuitHandler()
	for _, c := range lookCenters() {
		c.Send("removeObserver:", d.obj)
	}
	b.nsapp.Send("setDelegate:", darwin.ID(0))
	d.obj.Release()
	*d = appDelegate{}
}
