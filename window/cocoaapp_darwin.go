//go:build darwin

package window

import "git.radon.win/radon/radui-go/v2/platform/darwin"

// The application delegate. AppKit asks NSApp's delegate before it
// handles a reopen (a click on the Dock icon, or opening the running
// app again from the Finder); with no delegate the app never hears of
// it. The delegate is an object of a class whose methods are radlib's
// stub (platform/darwin DefineClass), so AppKit's call is recorded, not
// run in Go, and drainStub's Dispatch hands it to appDelegate.take,
// which queues a ReopenEvent. The class implements no other delegate
// method, so AppKit keeps its defaults for the rest (terminate: still
// ends the process; the app does not quit when its last window closes).

const (
	appDelegateClass = "RaduiAppDelegate"
	selReopen        = "applicationShouldHandleReopen:hasVisibleWindows:"
)

var appDelegateMethods = []darwin.Method{
	{Sel: selReopen, Types: "B@:@B"}, // BOOL (NSApplication *, BOOL), as dnd_darwin.go spells BOOL
}

// appDelegate is NSApp's delegate while the backend runs. NSApp is one
// per process but the delegate is per App (per backend): a second App
// in the same process would replace the first's delegate, and closing
// either takes the delegate down, so only the last App opened gets
// ReopenEvents. RunApp, and apps in general, make one App.
type appDelegate struct {
	obj    darwin.ID // retained: NSApp holds its delegate weakly
	reopen darwin.SEL
	remove func() // unregisters take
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
	d.reopen = darwin.Sel(selReopen)
	d.remove = darwin.HandleRecorded(func(c darwin.Call) bool { return b.takeAppCall(c) })
	b.nsapp.Send("setDelegate:", d.obj)
}

// takeAppCall turns a recorded call to the delegate into an event. It
// reports whether the call was the delegate's.
func (b *cocoaBackend) takeAppCall(c darwin.Call) bool {
	d := &b.delegate
	if d.obj == 0 || c.Self != d.obj {
		return false
	}
	if c.Sel == d.reopen {
		// Ints: self, _cmd, the NSApplication, hasVisibleWindows.
		b.app.push(reopenFromCall(c.Ints))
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
	b.nsapp.Send("setDelegate:", darwin.ID(0))
	d.obj.Release()
	*d = appDelegate{}
}
