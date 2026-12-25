//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// Hide, Show, Activate, SetKeepAbove and RequestAttention on macOS. Hide
// and Show run in the owned-window tests, on GitHub's runners and a real
// Mac; the others are untested.

func (cw *cocoaWindow) hide() {
	pool := darwin.PoolPush() // as in close
	defer darwin.PoolPop(pool)
	wasKey := cw.win.SendBool("isKeyWindow")
	cw.detachFromOwner() // a child window would come back with its owner
	cw.win.Send("orderOut:", darwin.ID(0))
	cw.seenVisible = false // not on screen again yet after Show
	cw.offScreen()
	if wasKey {
		cw.passKey()
	}
}

// offScreen ends what the mouse was doing in a window that was hidden or
// minimized: AppKit sends it neither the mouse-up nor a mouse-exited.
func (cw *cocoaWindow) offScreen() {
	for i := len(cw.held) - 1; i >= 0; i-- {
		cw.b.app.push(ButtonEvent{cw.w, cw.held[i], false, lostPos, lostPos, cw.b.mods})
	}
	cw.held = cw.held[:0]
	if cw.inContent {
		cw.leave()
	}
}

func (cw *cocoaWindow) show() {
	if !cw.asSheet { // a sheet is put up by attachToOwner's queue
		cw.win.Send("orderFront:", darwin.ID(0))
	}
	cw.attachToOwner()
	cw.sync()
}

func (cw *cocoaWindow) activate(string) bool {
	if cw.asSheet {
		return cw.activateSheet()
	}
	if cw.win.SendBool("isMiniaturized") {
		cw.win.Send("deminiaturize:", darwin.ID(0))
	}
	cw.b.nsapp.Send("activateIgnoringOtherApps:", true)
	cw.win.Send("makeKeyAndOrderFront:", darwin.ID(0))
	cw.sync()
	return true
}

// requestAttention bounces the dock icon once (NSInformationalRequest);
// AppKit does nothing while the app is active.
func (cw *cocoaWindow) requestAttention() bool {
	const informational = 10 // NSInformationalRequest
	cw.b.nsapp.Send("requestUserAttention:", int64(informational))
	return true
}

func (cw *cocoaWindow) setKeepAbove(on bool) bool {
	if cw.asSheet {
		return false // it is where its owner is
	}
	cw.keepAbove = on
	cw.win.Send("setLevel:", int64(cw.level())) // a tool window floats anyway
	cw.relevelTools()                           // they may follow this one's level
	return true
}

func (cw *cocoaWindow) setShortcutCapture(on bool) bool {
	cw.shortcutCapture = on // handle reads it
	return true
}
