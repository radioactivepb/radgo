package window

import "fmt"

// Touch, pen and touchpad gesture input (#188).
//
// Backends report raw input with App.pushTouch and App.pushPen, which
// also send the emulated pointer and button events (unless the window's
// Options.NoTouchEmulation is set), and gestures with App.push.

// TouchKind distinguishes touch events.
type TouchKind uint8

// TouchKind values.
const (
	TouchDown   TouchKind = iota // a finger touched the screen
	TouchMove                    // it moved
	TouchUp                      // it was lifted
	TouchCancel                  // the system took the touch over (a system gesture): no TouchUp follows
)

// TouchEvent reports one touch point on a touchscreen. Each finger has
// an ID that stays the same from its TouchDown to its TouchUp or
// TouchCancel; an ID can be used again for a later finger. Every
// TouchDown the app sees is followed by a TouchUp or TouchCancel with
// the same ID while the window is open; a window that closes (a popup
// dismissed under the finger) reports nothing more about the fingers
// on it, so forget them with the window. A finger that went down on the
// window keeps reporting to it when it moves outside.
//
// Unless Options.NoTouchEmulation is set, the first finger down (while
// no other finger and no pen tip is down) is also reported as the
// pointer: a PointerMove and a left ButtonEvent press where it went
// down, PointerMove while it moves, and the release then a PointerLeave
// when it is lifted or cancelled. Those emulated events come right
// after the TouchEvent they follow from. Further fingers are reported
// only as TouchEvents.
//
// The release that follows a TouchCancel is not a click: the system
// took the finger over. An app that handles pointer events from a raw
// Window should treat a left release that comes right after a
// TouchCancel of the emulating finger as a cancelled press (widget.Root
// does: it cancels the press and drops that release and leave).
type TouchEvent struct {
	// Window is the window the event concerns, Kind what happened, ID
	// which finger, X and Y where (logical pixels, relative to the
	// content's top-left corner) and Mods the modifiers held.
	Window *Window
	Kind   TouchKind
	ID     int
	X, Y   float64
	Mods   Mods
}

// PenKind distinguishes pen (stylus) events.
type PenKind uint8

// PenKind values.
const (
	PenEnter PenKind = iota // the pen came within range over the window (hovering)
	PenLeave                // it left the window or went out of range
	PenMove                 // it moved, hovering or touching
	PenDown                 // its tip touched the tablet or screen
	PenUp                   // its tip was lifted
)

// PenEvent reports a pen (stylus) on a drawing tablet or a pen screen.
// A pen reports a PenEnter before anything else and a PenLeave last,
// and every PenDown is followed by a PenUp before the PenLeave.
//
// Unless Options.NoTouchEmulation is set, the pen is also reported as
// the pointer: PointerEnter, PointerMove and PointerLeave as it hovers
// and moves, and a left ButtonEvent press and release for the tip (a
// right one when the barrel button is held as the tip goes down, as on
// Windows). The emulated events come right after the PenEvent they
// follow from.
type PenEvent struct {
	// Window is the window the event concerns, Kind what happened, X
	// and Y where (logical pixels) and Mods the modifiers held.
	Window *Window
	Kind   PenKind
	X, Y   float64
	// Pressure is how hard the tip presses, from 0 to 1: 0 while
	// hovering, and 1 when touching on a pen that does not report
	// pressure.
	Pressure float64
	// TiltX and TiltY are the pen's tilt from upright, in degrees from
	// -90 to 90: positive TiltX leans the pen's top toward the right
	// (positive X), positive TiltY toward the bottom. 0 where the
	// device does not report tilt.
	TiltX, TiltY float64
	// Eraser is set when the pen's eraser end is in use, or the tool is
	// an eraser.
	Eraser bool
	// BarrelButton is set while the button on the pen's side is held.
	BarrelButton bool
	Mods         Mods
}

// GestureKind distinguishes touchpad gestures.
type GestureKind uint8

// GestureKind values. A gesture is a Begin, any number of Updates and an
// End; gestures of different kinds do not overlap.
const (
	// GesturePinchBegin to GesturePinchEnd are two or more fingers
	// moving apart or together (zoom), turning (rotate) or both.
	GesturePinchBegin GestureKind = iota
	GesturePinchUpdate
	GesturePinchEnd
	// GestureSwipeBegin to GestureSwipeEnd are three or more fingers
	// moving together (two-finger motion is scrolling, a ScrollEvent).
	GestureSwipeBegin
	GestureSwipeUpdate
	GestureSwipeEnd
	// GestureHoldBegin and GestureHoldEnd are fingers resting on the
	// touchpad without moving (used to stop kinetic scrolling).
	GestureHoldBegin
	GestureHoldEnd
)

// GestureEvent reports a touchpad gesture over the window, at the
// pointer's position. Touchscreen fingers are reported as TouchEvents,
// not gestures: package widget turns two-finger touches into pinches
// itself. On Windows a precision touchpad's pinch arrives as Control
// wheel messages; they become pinches only when Windows says they came
// from a touchpad, so Control with a high-resolution mouse wheel stays a
// ScrollEvent (on Windows before 10 version 1709, which cannot say, a
// Control wheel step of less than a notch is taken as a pinch).
type GestureEvent struct {
	// Window is the window the event concerns and Kind what happened.
	Window *Window
	Kind   GestureKind
	// X and Y are the pointer's position (logical pixels).
	X, Y float64
	// Scale is the pinch's size relative to its start: 1 at the start,
	// 2 when the fingers are twice as far apart. It is 1 for other
	// kinds.
	Scale float64
	// Rotation is how far the pinch has turned since its start, in
	// degrees, positive clockwise.
	Rotation float64
	// DX and DY are how far the fingers' centre moved since the
	// previous event of the gesture, in logical pixels (pinch and
	// swipe updates).
	DX, DY float64
	// Fingers is the number of fingers, 0 where the platform does not
	// say.
	Fingers int
	// Cancelled is set on an End when the gesture was cancelled (taken
	// over by the system, or a finger was added) rather than finished.
	Cancelled bool
	Mods      Mods
}

// Target returns the window the event is for (Event).
func (e TouchEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e PenEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e GestureEvent) Target() *Window { return e.Window }

// touchBackend is implemented by backends that deliver TouchEvent,
// PenEvent and GestureEvent.
type touchBackend interface {
	// touchInput returns nil when the backend reports touch, pen and
	// gesture input, or why not.
	touchInput() error
}

// TouchInput reports whether the backend delivers TouchEvent, PenEvent
// and GestureEvent: nil when it does (Wayland, Windows, macOS), or an
// error wrapping ErrUnsupported (X11, and no backend). On macOS only
// pens and touchpad gestures exist; on Wayland each kind also needs the
// compositor's support (wl_touch, tablet-v2, pointer-gestures), and a
// compositor without it simply sends none.
//
// Where it fails, the window system usually still moves the mouse
// pointer for a touchscreen or a pen (X11 does), so plain pointer and
// button events arrive as from a mouse.
func (a *App) TouchInput() error {
	if a.err != nil {
		return a.err
	}
	if tb, ok := a.be.(touchBackend); ok {
		return tb.touchInput()
	}
	return fmt.Errorf("window: touch, pen and gesture input on this backend: %w", ErrUnsupported)
}

// touchState is a window's pointer emulation for touch and pen input.
type touchState struct {
	down    int    // touch points down
	primary int    // the emulated touch's ID
	emuT    bool   // a touch is emulating the pointer
	penDown bool   // the pen's tip is down (emulated press)
	penBtn  Button // the emulated button the tip holds, 0 none
}

// pushTouch queues e and the pointer events it emulates.
func (a *App) pushTouch(e TouchEvent) {
	w := e.Window
	if w == nil {
		return
	}
	ts := &w.touch
	a.push(e)
	emu := !w.noTouchEmu
	switch e.Kind {
	case TouchDown:
		ts.down++
		if ts.down == 1 && !ts.penDown && !ts.emuT {
			ts.emuT, ts.primary = true, e.ID
			if emu {
				a.push(PointerEvent{w, PointerMove, e.X, e.Y, e.Mods})
				a.push(ButtonEvent{w, ButtonLeft, true, e.X, e.Y, e.Mods})
			}
		}
	case TouchMove:
		if ts.emuT && e.ID == ts.primary && emu {
			a.push(PointerEvent{w, PointerMove, e.X, e.Y, e.Mods})
		}
	case TouchUp, TouchCancel:
		if ts.down > 0 {
			ts.down--
		}
		if ts.emuT && e.ID == ts.primary {
			ts.emuT = false
			if emu {
				a.push(ButtonEvent{w, ButtonLeft, false, e.X, e.Y, e.Mods})
				a.push(PointerEvent{w, PointerLeave, e.X, e.Y, e.Mods})
			}
		}
	}
}

// pushPen queues e and the pointer events it emulates.
func (a *App) pushPen(e PenEvent) {
	w := e.Window
	if w == nil {
		return
	}
	ts := &w.touch
	a.push(e)
	emu := !w.noTouchEmu && !ts.emuT
	switch e.Kind {
	case PenEnter:
		if emu {
			a.push(PointerEvent{w, PointerEnter, e.X, e.Y, e.Mods})
		}
	case PenMove:
		if emu {
			a.push(PointerEvent{w, PointerMove, e.X, e.Y, e.Mods})
		}
	case PenDown:
		if ts.penDown {
			return
		}
		ts.penDown = true
		if emu {
			ts.penBtn = ButtonLeft
			if e.BarrelButton {
				ts.penBtn = ButtonRight
			}
			a.push(ButtonEvent{w, ts.penBtn, true, e.X, e.Y, e.Mods})
		}
	case PenUp:
		if !ts.penDown {
			return
		}
		ts.penDown = false
		ts.penRelease(a, e)
	case PenLeave:
		ts.penDown = false // a backend that lost the tip's release
		ts.penRelease(a, e)
		if emu {
			a.push(PointerEvent{w, PointerLeave, e.X, e.Y, e.Mods})
		}
	}
}

// penRelease releases the emulated button the pen's tip pressed, if any.
func (ts *touchState) penRelease(a *App, e PenEvent) {
	if ts.penBtn != 0 {
		a.push(ButtonEvent{e.Window, ts.penBtn, false, e.X, e.Y, e.Mods})
		ts.penBtn = 0
	}
}
