package window

// SuspendEvent reports that nothing of a top-level window can be seen
// any more (Suspended true), or that it can be again: it is minimized,
// wholly covered, on another workspace, or the screen is locked or off,
// as far as the window system tells. An app can stop animations,
// blinking and polling that only serve to be seen, and must start them
// again at the event with Suspended false. It may still draw.
//
// It is a hint. A window can be out of sight without an event, where
// the platform does not say:
//
//   - Wayland: what the compositor marks suspended (xdg_toplevel,
//     version 6); which of the cases that covers, and how soon, is the
//     compositor's choice, and older compositors report nothing.
//   - X11: _NET_WM_STATE_HIDDEN only, which the window manager sets for
//     a minimized window and, some of them, for a shaded one. Covered
//     windows, other workspaces and a locked screen are not reported.
//   - Windows: minimized windows, and owned windows while their owner is
//     minimized. Covered windows, other virtual desktops and a locked
//     screen are not reported.
//   - macOS: the window's occlusion state, which covers all of the
//     cases, once the window has been on screen; minimized also before
//     that.
//
// There is one event per change, and none for a change that is over
// before the app gets its event. A window that can be seen when it
// opens gets none, and neither does Close. Popups get none: they go
// with their top-level window. Hide is the app's own doing and is not
// reported (see Visible), but a suspended window stops being suspended
// when it is hidden, with an event, so that nothing stays stopped after
// Show; if it is shown where it still cannot be seen, another event may
// follow.
//
// A SuspendEvent also reaches a window that a modal window holds back.
//
// Experimental: new in 0.6.
type SuspendEvent struct {
	// Window is the window the event concerns; Suspended says whether
	// nothing of it can be seen now.
	Window    *Window
	Suspended bool

	own bool // from setSuspended, not the app's own (Post)
}

// Target returns the window the event is for (Event).
func (e SuspendEvent) Target() *Window { return e.Window }

// Suspended reports whether nothing of the window can be seen now, as
// far as the window system tells; SuspendEvent says what that covers on
// each platform. It is false where the platform does not say, for a
// hidden or closed window, and for a new one until the window system
// says otherwise. For a popup it is that of its Toplevel.
//
// Experimental: new in 0.6.
func (w *Window) Suspended() bool { return !w.closed && w.Toplevel().suspended }

// setSuspended records what the backend saw, or that Hide ends it, and
// reports a change.
func (w *Window) setSuspended(on bool) {
	if w.closed || w.parent != nil || on && w.hidden || on == w.suspended {
		return
	}
	w.suspended = on
	w.app.push(SuspendEvent{w, on, true})
}

// news reports whether the app, which is about to be given e, needs it,
// and takes it as given. A change that is over by now is left out: Hide,
// Show and Activate of a minimized window end the suspension twice.
func (e SuspendEvent) news() bool {
	if !e.own {
		return true
	}
	w := e.Window
	if e.Suspended != w.suspended || e.Suspended == w.toldSuspended {
		return false
	}
	w.toldSuspended = e.Suspended
	return true
}

// macSuspended decides from NSWindow's occlusionState and isMiniaturized.
// A window not yet on screen also reads as not visible, so that counts
// only once it has been visible; seen remembers that.
func macSuspended(occlusion uint64, miniaturized bool, seen *bool) bool {
	const visible = 1 << 1 // NSWindowOcclusionStateVisible
	if occlusion&visible != 0 {
		*seen = true
		return miniaturized
	}
	return miniaturized || *seen
}

// winOwnerDown reads WM_SHOWWINDOW's lParam: whether Windows has an owned
// window off the screen because its owner is minimized. was stands where
// the message is about something else.
func winOwnerDown(was bool, status uintptr) bool {
	switch status {
	case 1: // SW_PARENTCLOSING
		return true
	case 3: // SW_PARENTOPENING
		return false
	}
	return was
}
