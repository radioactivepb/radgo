//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// Window.Suspended on macOS: the window's occlusion state, read by sync.

const selOcclusion = "raduiOcclusionChanged:" // our own, for observeOcclusion

// observeOcclusion has the delegate told when a window's occlusion state
// changes. It takes the notification that windowDidChangeOcclusionState:
// hangs on, as the windows have no delegate. Recording the call ends the
// wait in nextEventMatchingMask, and sync then reads the state.
func (b *cocoaBackend) observeOcclusion() {
	name := darwin.Global("NSWindowDidChangeOcclusionStateNotification")
	if name == 0 || darwin.SetReply(selOcclusion, darwin.Reply{Record: true}) != nil {
		return
	}
	darwin.Class("NSNotificationCenter").Send("defaultCenter").Send("addObserver:selector:name:object:",
		b.delegate.obj, darwin.Sel(selOcclusion), name, darwin.ID(0))
}

func (cw *cocoaWindow) syncSuspended() {
	if cw.w.hidden {
		cw.seenVisible = false
		return
	}
	cw.w.setSuspended(macSuspended(uint64(cw.win.SendUint("occlusionState")), cw.win.SendBool("isMiniaturized"), &cw.seenVisible))
}
