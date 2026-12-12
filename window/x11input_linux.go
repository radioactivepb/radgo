//go:build linux

package window

import (
	"math"
	"os"

	"git.radon.win/radon/radui-go/internal/x11"
)

// Smooth scrolling on X11 with XInput 2.1 or later.
//
// The app's windows select XI_ButtonPress, XI_ButtonRelease and XI_Motion
// for the master pointers, so the server sends those instead of the core
// events (it delivers the first of XI2, XI1 and core that a window
// selects). They are turned into core InputEvents and go through the same
// code as core events; core events still come for a popup's pointer grab
// from outside the app's windows.
//
// Scrolling: a scroll valuator holds an absolute position, and its scroll
// class gives the change for one wheel notch (the increment), so a delta
// is (value - previous value) / increment in notches, the unit of
// ScrollEvent. The previous value (the baseline) comes from XIQueryDevice
// at start and on entering a window (the pointer was elsewhere, so the
// values moved), and from XI_DeviceChanged, which replaces a master's
// classes when another slave device drives it. Without a baseline an
// event only sets one.
//
// For every smooth change the server also sends legacy button 4 to 7
// presses marked XIPointerEmulated, which are dropped; for a real button
// 4 to 7 (a plain wheel, or XTEST) it sends a valuator change marked
// emulated, which only moves the baseline, and the button is the scroll.
// So each scroll is reported once. Precise is set when a delta is not a
// whole number of notches (touchpads, high-resolution wheels): XI2 does
// not say what kind of device scrolled.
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
	b.xi, b.xiPtr = xi, ptr
	b.xiBaselines()
}

// grabPointer grabs the pointer for a popup, with owner events, and
// reports whether it got it. With XI2 it is an XI2 grab: a core grab
// would fail while a button pressed in one of the app's windows holds
// the XI2 implicit grab (a menu opened on a press).
func (b *x11Backend) grabPointer(win uint32) bool {
	if b.xi != nil {
		st, err := b.xi.GrabDevice(win, b.xiPtr, x11.XIMask(x11.XIButtonPress, x11.XIButtonRelease, x11.XIMotion))
		return err == nil && st == x11.GrabSuccess
	}
	const mask = x11.ButtonPressMask | x11.ButtonReleaseMask | x11.EnterWindowMask | x11.LeaveWindowMask | x11.PointerMotionMask
	st, err := b.c.GrabPointer(win, mask)
	return err == nil && st == x11.GrabSuccess
}

// ungrabPointer releases grabPointer's grab.
func (b *x11Backend) ungrabPointer() {
	if b.xi != nil {
		b.xi.UngrabDevice(b.xiPtr)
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
	devs, err := b.xi.QueryDevice(x11.XIAllMasterDevices)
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
	if code != x11.EvMotionNotify && de.Detail >= 4 && de.Detail <= 7 && de.Flags&x11.XIPointerEmulated != 0 {
		return // emulated from a smooth scroll, which was reported
	}
	var dx, dy float64
	scrolled := false
	if code == x11.EvMotionNotify {
		dx, dy, scrolled = b.scroll.Scroll(de)
	}
	if b.skipPointer(ww, code, ie) {
		return
	}
	b.state = ie.State
	switch code {
	case x11.EvButtonPress, x11.EvButtonRelease:
		ww.button(ie, code == x11.EvButtonPress)
		return
	}
	_, hasX := de.Valuator(0)
	_, hasY := de.Valuator(1)
	if hasX || hasY || !de.HasValuators() {
		ww.motion(ie)
	}
	if scrolled && (dx != 0 || dy != 0) {
		x, y := ww.pos(ie)
		precise := dx != math.Trunc(dx) || dy != math.Trunc(dy)
		b.app.push(ScrollEvent{ww.w, dx, dy, precise, x, y, b.keys.mods(ie.State)})
	}
}
