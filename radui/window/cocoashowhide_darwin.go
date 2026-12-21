//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// Hide, Show, Activate, SetKeepAbove and RequestAttention on macOS. Untested on a real
// Mac.

func (cw *cocoaWindow) hide() {
	cw.detachFromOwner() // a child window would come back with its owner
	cw.win.Send("orderOut:", darwin.ID(0))
}

func (cw *cocoaWindow) show() {
	cw.win.Send("orderFront:", darwin.ID(0))
	cw.attachToOwner()
	cw.sync()
}

func (cw *cocoaWindow) activate(string) bool {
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
	level := int64(normalLevel)
	if on {
		level = floatingLevel
	} else if cw.w.tool {
		level = int64(cw.toolLevel()) // a tool window floats anyway
	}
	cw.win.Send("setLevel:", level)
	return true
}
