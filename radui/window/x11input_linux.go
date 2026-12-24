//go:build linux

package window

import (
	"math"
	"os"

	"git.radon.win/radon/radgo/internal/x11"
)

// Smooth scrolling on X11 with XInput 2.1 or later.
//
// The app's windows select XI_ButtonPress, XI_ButtonRelease and XI_Motion
// for the master pointers, so the server sends those instead of the core
// events (it delivers the first of XI2, XI1 and core that a window
// selects). They are turned into core InputEvents and go through the same
// code as core events. A popup's pointer grab is an XI2 grab too, so
// events from outside the app's windows also come as XI2 events, on the
// grabbing popup; only the core fallback (no XI2) gets core events there.
//
// Scrolling: a scroll valuator holds an absolute position, and its scroll
// class gives the change for one wheel notch (the increment), so a delta
// is (value - previous value) / increment in notches, the unit of
// ScrollEvent. The previous value (the baseline) comes from XIQueryDevice
// at start and on every EnterNotify (the pointer was elsewhere, or another
// client's grab had the events, so the values moved), and from
// XI_DeviceChanged, which replaces a master's classes when another slave
// device drives it. Without a baseline an event only sets one.
// XIQueryDevice on Enter is a round trip: a valuator event already queued
// behind the Enter is older than the new baseline and gives a step back,
// then the same step forward with the next event (net zero; rare).
//
// For every smooth change the server also sends legacy button 4 to 7
// presses marked XIPointerEmulated. They are dropped when the Scroller
// knows a scroll valuator of that master; otherwise (XIQueryDevice
// failed, or a master added later) the emulated button is the scroll, as
// on the core path. For a real button
// 4 to 7 (a plain wheel, or XTEST) it sends a valuator change marked
// emulated, which only moves the baseline, and the button is the scroll.
// So each scroll is reported once. Precise is set when a delta is not a
// whole number of notches (touchpads, high-resolution wheels): XI2 does
// not say what kind of device scrolled.
//
// The libinput driver says that fingers left a touchpad with a scroll
// valuator that has not changed, the sign that GTK 3 goes by too; it
// becomes the ScrollEvent with End. Only a value that did not change since
// the last event counts (Scroller.Stop): a queued event can be as new as
// a queried one. XI2 does not say that a scroll is a finger's, but a
// wheel does not send such events.
//
// Popup grabs take the master of the latest XI2 button press in the
// app's windows (the pointer that clicked), else the client pointer read
// at start. The client pointer is not re-read: XISetClientPointer sends
// no event, and XI_HierarchyChanged (masters added or removed) does not
// say which master the user is on; a grab of a master that is gone fails
// and is retried on the client pointer, also when the grab is handed back
// to a parent popup (the master went away while a submenu was open).
//
// The keyboard grab stays a core GrabKeyboard, which takes the master
// keyboard paired with the client pointer. With several masters (MPX)
// and a press on another one, the pointer grab is on that seat and the
// keyboard grab on the client pointer's. An XI2 grab of the pressing
// master's paired keyboard (its Attachment in XIQueryDevice) would fix
// that, but keys would then come only as XI2 key events, which this
// backend does not decode; MPX setups are rare, so it is left as is.
//
// Without XInput 2.1 (or with RADUI_X11_NOXI2 set, a testing switch) the
// wheel is core buttons 4 to 7.

// initXI sets up XInput 2 when the server has 2.1 or later.
func (b *x11Backend) initXI() {
	if os.Getenv("RADUI_X11_NOXI2") != "" {
		return
	}
	xi, err := b.c.NewXInput()
	if err != nil {
		return
	}
	if err := xi.SelectEvents(b.scr.Root, x11.XIAllMasterDevices, x11.XIMask(x11.XIDeviceChanged)); err != nil {
		return
	}
	ptr, err := xi.ClientPointer()
	if err != nil || ptr == 0 {
		return
	}
	b.xi, b.xiPtr, b.xiQuery = xi, ptr, xi.QueryDevice
	b.xiBaselines()
}

// grabPointer grabs the pointer for a popup, with owner events, and
// reports whether it got it. With XI2 it is an XI2 grab: a core grab
// would fail while a button pressed in one of the app's windows holds
// the XI2 implicit grab (a menu opened on a press).
func (b *x11Backend) grabPointer(win uint32) bool {
	if b.xi != nil {
		mask := x11.XIMask(x11.XIButtonPress, x11.XIButtonRelease, x11.XIMotion)
		dev := b.xiPtr
		switch {
		case b.ptrGrab && b.xiGrab != 0:
			dev = b.xiGrab // a submenu, or handing the grab back: same master
		case b.xiPress != 0:
			dev = b.xiPress
		}
		st, err := b.xi.GrabDevice(win, dev, mask)
		if err != nil && dev != b.xiPtr { // that master is gone
			dev = b.xiPtr
			st, err = b.xi.GrabDevice(win, dev, mask)
		}
		b.xiGrab = dev
		return err == nil && st == x11.GrabSuccess
	}
	const mask = x11.ButtonPressMask | x11.ButtonReleaseMask | x11.EnterWindowMask | x11.LeaveWindowMask | x11.PointerMotionMask
	st, err := b.c.GrabPointer(win, mask)
	return err == nil && st == x11.GrabSuccess
}

// ungrabPointer releases grabPointer's grab.
func (b *x11Backend) ungrabPointer() {
	if b.xi != nil {
		b.xi.UngrabDevice(b.xiGrab)
		return
	}
	b.c.UngrabPointer()
}

// selectXI selects the XI2 pointer events on one of the app's windows.
func (b *x11Backend) selectXI(win uint32) {
	if b.xi != nil {
		b.xi.SelectEvents(win, x11.XIAllMasterDevices, x11.XIMask(x11.XIButtonPress, x11.XIButtonRelease, x11.XIMotion))
	}
}

// xiBaselines reads the master pointers' scroll classes and valuator
// values. If that fails, the baselines are dropped instead.
func (b *x11Backend) xiBaselines() {
	if b.xi == nil {
		return
	}
	devs, err := b.xiQuery(x11.XIAllMasterDevices)
	if err != nil {
		b.scroll.Reset()
		return
	}
	for _, d := range devs {
		if d.Use == x11.XIMasterPointer {
			b.scroll.SetDevice(d.ID, d.DeviceClasses)
		}
	}
}

// xiEvent handles ev if it is an XI2 event, and reports whether it was.
func (b *x11Backend) xiEvent(ev []byte) bool {
	if b.xi == nil {
		return false
	}
	typ, ok := b.xi.IsXIEvent(ev)
	if !ok {
		return false
	}
	switch typ {
	case x11.XIDeviceChanged:
		if dc, err := x11.DecodeDeviceChanged(ev); err == nil {
			b.scroll.SetDevice(dc.Device, dc.DeviceClasses)
		} else {
			b.scroll.Reset()
		}
	case x11.XIButtonPress, x11.XIButtonRelease, x11.XIMotion:
		de, err := x11.DecodeDeviceEvent(ev)
		if err != nil {
			return true
		}
		ww := b.windows[de.Event]
		if ww == nil {
			return true
		}
		b.xiPointer(ww, &de)
	}
	return true
}

// xiPointer handles an XI2 button or motion event for ww.
func (b *x11Backend) xiPointer(ww *x11Window, de *x11.DeviceEvent) {
	ie := de.Input()
	code := uint8(x11.EvMotionNotify)
	switch de.Type {
	case x11.XIButtonPress:
		code = x11.EvButtonPress
	case x11.XIButtonRelease:
		code = x11.EvButtonRelease
	}
	if code != x11.EvMotionNotify && de.Detail >= 4 && de.Detail <= 7 && de.Flags&x11.XIPointerEmulated != 0 && b.scroll.Active(de.Device) {
		return // emulated from a smooth scroll, which was reported
	}
	if code == x11.EvButtonPress && (de.Detail < 4 || de.Detail > 7) {
		b.xiPress = de.Device
	}
	var dx, dy float64
	scrolled, stop := false, false
	if code == x11.EvMotionNotify {
		stop = b.scroll.Stop(de) // before Scroll takes the values
		dx, dy, scrolled = b.scroll.Scroll(de)
	}
	_, hasX := de.Valuator(0)
	_, hasY := de.Valuator(1)
	if stop && !hasX && !hasY {
		b.xiScrollEnd(ww, de, ie)
	}
	if b.dndPointer(ww, code, ie) || b.skipPointer(ww, code, ie) {
		return
	}
	b.state = ie.State
	switch code {
	case x11.EvButtonPress, x11.EvButtonRelease:
		ww.button(ie, code == x11.EvButtonPress)
		return
	}
	if hasX || hasY || !de.HasValuators() {
		ww.motion(ie)
	}
	if scrolled && (dx != 0 || dy != 0) {
		x, y := ww.pos(ie)
		precise := dx != math.Trunc(dx) || dy != math.Trunc(dy)
		b.app.push(ScrollEvent{Window: ww.w, DX: dx, DY: dy, Precise: precise, X: x, Y: y, Mods: b.keys.mods(ie.State), Time: b.clock.at(de.Time)})
		if b.xiScrolls == nil {
			b.xiScrolls = map[uint16]xiScroll{}
		}
		b.xiScrolls[de.Source] = xiScroll{de.Event, x, y}
	}
}

// xiScroll is where a device last scrolled: the window's id and the
// pointer's position in it.
type xiScroll struct {
	win  uint32
	x, y float64
}

// xiScrollEnd ends the scroll that de's device made, in the window that
// was told of it: the stop may come over another of the app's windows.
func (b *x11Backend) xiScrollEnd(ww *x11Window, de *x11.DeviceEvent, ie x11.InputEvent) {
	s, ok := b.xiScrolls[de.Source]
	if !ok {
		return // no scroll the app knows of, or its end already
	}
	delete(b.xiScrolls, de.Source)
	to := b.windows[s.win]
	if to == nil {
		return
	}
	if to == ww {
		s.x, s.y = ww.pos(ie)
	}
	b.app.push(ScrollEvent{Window: to.w, Precise: true, X: s.x, Y: s.y, Mods: b.keys.mods(ie.State), Time: b.clock.at(de.Time), End: true})
}
