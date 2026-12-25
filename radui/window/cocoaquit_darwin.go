//go:build darwin

package window

import (
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Quit in the Dock menu, Command-Q in the app switcher, AppleScript's
// "quit app" and a log out, restart or shut down all come as the Apple
// event 'aevt'/'quit'. AppKit's handler for it calls terminate:, which
// ends the process at once, so the app can't save. The app delegate
// takes the event instead, and the app gets what the app menu's Quit
// sends. The delegate's applicationShouldTerminate: can't do this: the
// stub answers before Go runs, "cancel" would call off a log out, and
// "later" runs a loop of AppKit's own in place of ours.

const (
	selQuit = "raduiQuit:reply:" // our own: the quit Apple event

	coreEventClass = uint32(0x61657674) // 'aevt', kCoreEventClass
	quitEventID    = uint32(0x71756974) // 'quit', kAEQuitApplication
)

func appleEvents() darwin.ID {
	return darwin.Class("NSAppleEventManager").Send("sharedAppleEventManager")
}

// setQuitHandler has the delegate take the quit Apple event. It must run
// after finishLaunching, where AppKit installs its own handler. The call
// is recorded, which ends the wait in nextEventMatchingMask
// (NotifyRecorded). Returning from it answers the event with no error.
// loginwindow then waits for the process to end, and gives up by itself
// after its time limit.
func (b *cocoaBackend) setQuitHandler() {
	d := &b.delegate
	if d.obj == 0 || darwin.SetReply(selQuit, darwin.Reply{Record: true}) != nil {
		return
	}
	d.quitSel = darwin.Sel(selQuit)
	appleEvents().Send("setEventHandler:andSelector:forEventClass:andEventID:",
		d.obj, d.quitSel, coreEventClass, quitEventID)
}

// takeQuit queues what the app menu's Quit does and has quitWait watch
// for an app that ignores it.
func (b *cocoaBackend) takeQuit() {
	b.menus.quit()
	b.delegate.quit.ask()
}

// startQuitGrace starts the grace time at the app's first poll after a
// quit. The timer only ends that poll's wait, which may have no other
// end: endIgnoredQuit then looks at the time.
func (b *cocoaBackend) startQuitGrace() {
	d := &b.delegate
	if !d.quit.polled(time.Now()) {
		return
	}
	if d.quitTimer != nil {
		d.quitTimer.Stop()
	}
	d.quitTimer = time.AfterFunc(quitGrace, b.wake)
}

// endIgnoredQuit ends the process, as AppKit's handler would have, when
// an app shows no window quitGrace after a quit and still polls. Only
// the poll calls it: an app that left its loop to save is not ended.
func (b *cocoaBackend) endIgnoredQuit() {
	shows := slices.ContainsFunc(b.windows, func(cw *cocoaWindow) bool { return cw.w.Visible() })
	if b.delegate.quit.over(time.Now(), shows) {
		b.nsapp.Send("terminate:", darwin.ID(0))
	}
}

// closeQuitHandler undoes setQuitHandler; part of closeAppDelegate. With
// no handler at all, a program that runs on after App.Close would call
// off a log out, so the event ends it again, as AppKit's handler did.
func (b *cocoaBackend) closeQuitHandler() {
	d := &b.delegate
	if d.quitTimer != nil {
		d.quitTimer.Stop()
	}
	if d.quitSel != 0 {
		appleEvents().Send("setEventHandler:andSelector:forEventClass:andEventID:",
			b.nsapp, darwin.Sel("terminate:"), coreEventClass, quitEventID)
	}
}
