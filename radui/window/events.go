package window

import "time"

// Event is any event delivered by App.Poll. Each event names the window it
// concerns.
//
// Poll also delivers the app's own Event types, posted with App.Post.
type Event interface {
	// Target returns the window the event concerns, or nil for events
	// about no window (desktop settings, the app's own posted events).
	Target() *Window
}

// CloseEvent means the user asked to close the window. The window stays
// open until Close is called.
type CloseEvent struct{ Window *Window }

// ResizeEvent reports a new content size. Width and Height are logical;
// FramebufferWidth and FramebufferHeight are device pixels.
type ResizeEvent struct {
	// Window is the window the event concerns, as Target returns it.
	Window                              *Window
	Width, Height                       int
	FramebufferWidth, FramebufferHeight int
}

// ScaleEvent reports a new HiDPI scale.
type ScaleEvent struct {
	// Window is the window the event concerns; Scale is its new device
	// pixels per logical pixel (2 on a typical HiDPI screen, fractional
	// values such as 1.5 where the desktop supports them).
	Window *Window
	Scale  float64
}

// FocusEvent reports gaining or losing keyboard focus.
type FocusEvent struct {
	// Window is the window the event concerns; Focused says whether it
	// now has the keyboard.
	Window  *Window
	Focused bool
}

// WindowState is how the window manager is showing a window.
//
// The zero WindowState is a normal window.
type WindowState struct {
	// Maximized and Fullscreen are set while the window is shown that
	// way.
	Maximized  bool
	Fullscreen bool
	Tiled      bool // docked against screen edges by a tiling layout
	Minimized  bool // macOS and Windows only: Wayland and X11 do not report it
}

// StateEvent reports that the window's state changed, by the user or
// after SetMaximized, SetFullscreen or Minimize.
type StateEvent struct {
	// Window is the window the event concerns; State is its new state.
	Window *Window
	State  WindowState
}

// KeyEvent reports a key press, release or auto-repeat. Keys still down
// when the window loses focus are reported released before the
// FocusEvent, and a release whose press happened before the window had
// focus is not reported.
//
// A release reported because the focus went ends the press and should not
// act on it: package widget's buttons don't click then.
//
// The text that a press types, a repeated one too, comes as a TextEvent right
// behind its KeyEvent: from the same Poll, with no other event between the
// two. A press with anything else behind it, or nothing, types no text. That
// is so for shortcuts, for keys such as Enter and the arrows, and for a dead
// key, whose accent comes with the text of the press after it. A press that an
// input method takes for itself has no TextEvent either, and on most systems
// no KeyEvent: what it does comes as IMEEvents.
type KeyEvent struct {
	// Window is the window the event concerns, as Target returns it.
	Window *Window
	// Key is the logical key for the current layout (what is printed on
	// the key), or KeyUnknown. A keypad key is KeyKP0 and so on with Num
	// Lock on and off alike; NavKey says when it navigates.
	Key Key
	// Code is the platform's physical key code (evdev code on Linux,
	// virtual key code on macOS, scan code on Windows with 0x100 added
	// for extended keys), stable across layouts.
	Code    uint32
	Pressed bool // false for a release
	Repeat  bool // a press repeated while the key is held
	Mods    Mods // the modifiers held, Caps Lock and Num Lock included
	// Layout is what the key means on the active layout beyond Key, for
	// programs such as terminals. A made-up event may leave it zero.
	Layout KeyLayout

	lost bool // a release the window made up (App.loseKeys)
}

// TextEvent carries text typed by a key press, after layout, modifiers
// and dead keys are applied. Control characters are not included.
//
// It comes right behind the KeyEvent of that press (see there). Text can also
// come without a press, from the Character Viewer of macOS, an on-screen
// keyboard, Alt with a number on the keypad on Windows, or another program:
// the event before it is then something else than a press.
type TextEvent struct {
	// Window is the window the event concerns; Text is UTF-8, often one
	// character, sometimes more (a dead key that did not combine).
	Window *Window
	Text   string
}

// PointerEvent reports pointer motion, entry and exit. X and Y are logical
// coordinates relative to the content's top-left corner.
type PointerEvent struct {
	// Window is the window the event concerns, Kind what happened, X
	// and Y where (logical pixels), Mods the modifiers held.
	Window *Window
	Kind   PointerKind
	X, Y   float64
	Mods   Mods
}

// PointerKind distinguishes pointer events.
type PointerKind uint8

// PointerKind values: the pointer moved within the window, came into
// it, or left it.
const (
	PointerMove PointerKind = iota
	PointerEnter
	PointerLeave
)

// ButtonEvent reports a mouse button press or release. Every press the
// app sees is followed by a release, even when the window system ends a
// drag without one (another client grabbing the pointer, a workspace
// switch): the window then reports the release itself, at the last known
// position, before the PointerLeave. On Windows it reports it at a
// position far outside the window, so that it is no click. On macOS a
// release that got lost (another program's or the system's own loop took
// it) is reported there too, at the next move or press. Also on
// macOS, a left press on the outer few points of a resizable window's
// content, which are its resize border too, is reported when the pointer
// moves or the button goes up, and not at all when it resizes the window.
type ButtonEvent struct {
	// Window is the window the event concerns, Button the button and
	// Pressed whether it went down; X and Y are where, in logical
	// pixels, and Mods the modifiers held.
	Window  *Window
	Button  Button
	Pressed bool
	X, Y    float64
	Mods    Mods
}

// Button is a mouse button.
type Button uint8

// Button values.
const (
	ButtonLeft Button = iota + 1
	ButtonRight
	ButtonMiddle
	ButtonBack
	ButtonForward
	ButtonOther
)

// ScrollEvent reports scrolling. Positive DY scrolls down, positive DX right.
//
// What DX and DY count depends on the device:
//   - A wheel gives 1 for each notch. How far a notch scrolls is up to the
//     app; about 3 lines of text are usual. A wheel with finer steps gives
//     parts of a notch, and macOS makes a notch count more or less with
//     the speed of the wheel.
//   - A touchpad gives lines of 10 logical pixels, usually parts of one, so
//     DY*10 is how far the content moves under the fingers. On Windows, and on
//     X11, a touchpad counts in notches as a wheel does.
//
// Precise tells the two apart where the system does. It is set for touchpads
// and other smooth sources on Wayland and macOS. X11 and Windows don't name the
// device: there it is set for a delta that is not a whole number of notches.
//
// An app that scrolls on after the fingers left a touchpad (kinetic
// scrolling) takes their speed from the DX, DY and Time of the latest
// events and starts at one with End && !Momentum. Not every scroll has
// an End, and an End can come long after the last movement: the fingers
// rested, so there is no speed left.
type ScrollEvent struct {
	// Window is the window the event concerns. X and Y are the
	// pointer's position (logical pixels) and Mods the modifiers held.
	Window  *Window
	DX, DY  float64
	Precise bool
	X, Y    float64
	Mods    Mods
	// Time is when it happened, on the window system's own event clock,
	// whose start is unspecified: only the difference of two
	// ScrollEvents' times means something. Zero where unknown.
	Time time.Duration
	// End says that the fingers left the touchpad. DX and DY are usually
	// 0 then. A wheel has no End.
	//
	// On Wayland it comes when the compositor says that the fingers
	// lifted, and also when the pointer leaves the window during the
	// scroll, as the lift would then not be heard of (Time is then an
	// estimate). On X11 only the libinput driver reports the lift, and
	// it is not heard of when the pointer is over another program by
	// then. On macOS it is the end of the gesture. Windows does not say
	// when the fingers leave: End never comes there.
	End bool
	// Momentum says that the system itself scrolls on after the fingers
	// left, as macOS does: it is set on the events the system makes then,
	// and on the End event before them, so that an app with kinetic
	// scrolling of its own starts it at End && !Momentum only. macOS sets
	// it on every End, also when no events follow (the fingers rested
	// before they left, or the user turned that scrolling off). Always
	// false elsewhere.
	//
	// Nothing marks the end of these events: they fade out, or stop short
	// when the user puts fingers back on the touchpad. An app that must
	// know, to settle on a row say, waits until none has come for a
	// moment.
	Momentum bool
}

// DropKind distinguishes drag-and-drop events.
type DropKind uint8

const (
	DropEnter DropKind = iota // a drag came over the window; Mimes lists what it carries
	DropMove                  // it moved
	DropLeave                 // it left, or was dropped with nothing accepted
	DropDrop                  // it was dropped; Mime and Data hold the accepted type's data
)

// DropEvent reports a drag from another application (or this one) over
// the window. To take the drop, call Window.AcceptDrop with one of the
// offered types while handling DropEnter or DropMove.
//
// On Windows, files that exist only inside the source (a mail attachment,
// a file in a zip folder) are written to a temporary folder when a
// text/uri-list is dropped. Copy what you keep: App.Close removes them, so an
// app that ends without it leaves them until a later one takes such a
// drop.
//
// Also on Windows, some sources fetch a text/uri-list's files only when it
// is dropped: a mail from the new Outlook, a download link in a web page.
// The window goes on working meanwhile, and DropDrop, or DropLeave if the
// files don't come, follows once they are there, at the point of the
// release. A DropMove with Released set says that this wait began. For
// its first 30 seconds the window takes no other drag; after that a new
// drag ends the wait with DropLeave. The new Outlook gives nothing on the
// first drag of a mail that was not selected before, nor to Explorer then:
// the user can select the mail first, or drag it again. An attachment
// tried with it was not offered to other programs at all.
//
// On Wayland every drop is waited for in that way: the source sends the
// data once the drag is let go, and the drop fails with DropLeave when it
// sends nothing for 10 seconds, or more than 64 MiB.
type DropEvent struct {
	// Window is the window the event concerns, Kind what happened, and
	// X and Y the pointer's position in logical pixels.
	Window *Window
	Kind   DropKind
	X, Y   float64
	Mimes  []string // DropEnter
	Mime   string   // DropDrop
	Data   []byte   // DropDrop
	// Action, on DropDrop, is what the source is told: DragCopy, or
	// DragMove when it may delete its own copy, which the app then has to
	// keep. A move comes only after AcceptDropMove; and on Windows, for
	// anything but files, from a source that offers nothing else.
	//
	// Experimental: package widget can't take a move yet, and Windows and
	// macOS have none; see AcceptDropMove.
	Action DragAction
	// Mods are the modifier keys held while the drag is over the window
	// (DropEnter, DropMove) and, on DropDrop and a DropMove with Released
	// set, as it was let go. A window a drag is over need not have the
	// keyboard, so KeyEvent and PointerEvent don't tell them. A change
	// with the pointer at rest comes as a DropMove, where the system says.
	// Only ModsKnown tells "nothing held" from "not told".
	//
	// Experimental: new in 0.7, and not tried on real desktops.
	Mods Mods
	// ModsKnown says that the system told the modifiers: Mods is 0 and
	// means nothing otherwise. Windows tells Shift, Control and Alt.
	// Wayland tells them only while a window of the app has the keyboard,
	// as in a drag the app started, and compositors differ in whether they
	// report a change made during a drag. A DropLeave has none, nor has
	// the DropDrop of files that Windows had to wait for (the Released
	// DropMove before it has).
	//
	// Experimental: new in 0.7, and not tried on real desktops.
	ModsKnown bool

	late *moveDrop // a move whose source is still to be told
	// Released is set on the DropMove that says the drag was let go and
	// its DropDrop or DropLeave will follow. AcceptDrop does nothing
	// after it. On Wayland every drop that the app accepted has it; on
	// Windows only one that the source has yet to fetch; elsewhere none.
	Released bool
}

// DragAction says what happened to data dragged out of the app.
type DragAction uint8

// DragAction values.
const (
	DragNone DragAction = iota // cancelled or refused
	DragCopy
	DragMove // the app should delete what it dragged
)

// DragEndEvent reports the end of a drag started with Window.StartDrag.
// Action is what the receiver chose. On Wayland a drag offers both a
// copy and a move, and on X11 a target may answer a copy request with
// a move, so a DragMove can come where the user did not ask for one.
type DragEndEvent struct {
	// Window is the window the drag started from; Action is what the
	// receiver did with the data.
	Window *Window
	Action DragAction
	// Kind says whether the user dropped the drag or cancelled it;
	// DragEndUnknown (zero) where the platform cannot tell. macOS does
	// not say: there it is worked out from the last button release and
	// key press.
	Kind DragEndKind
	// ScreenX and ScreenY are where the pointer was when the drag ended,
	// in the coordinates of Window.ScreenPosition. ScreenKnown is false
	// where the platform does not say (Wayland).
	ScreenX, ScreenY int
	ScreenKnown      bool
}

// DragEndKind says how a drag the app started ended, where the platform
// tells.
type DragEndKind uint8

const (
	// DragEndUnknown: the platform did not say.
	DragEndUnknown DragEndKind = iota
	// DragEndDropped: the user let go of the drag, whether or not a
	// target took it.
	DragEndDropped
	// DragEndCancelled: the user pressed Escape, or the desktop
	// cancelled the drag.
	DragEndCancelled
)

// String returns the constant's name without its prefix, such as
// "dropped".
func (k DragEndKind) String() string {
	switch k {
	case DragEndDropped:
		return "dropped"
	case DragEndCancelled:
		return "cancelled"
	}
	return "unknown"
}

// IMEEvent is an update from an input method (IBus, Fcitx, the macOS
// text system, IMM32 on Windows): delete DeleteBefore and DeleteAfter
// bytes around the caret, insert Commit at it, then show Preedit,
// uncommitted, at the caret. Only windows that called EnableTextInput
// get them; typed text the input method does not handle still arrives
// as TextEvent.
type IMEEvent struct {
	// Window is the window the event concerns. Preedit is the
	// uncommitted text to show (empty to end composition), Commit the
	// text to insert, and DeleteBefore and DeleteAfter are byte counts.
	Window                    *Window
	Preedit                   string
	CursorBegin, CursorEnd    int // the input method's cursor in Preedit, bytes; -1 hides it
	Commit                    string
	DeleteBefore, DeleteAfter int
}

// TextInputSpec describes the focused text field to the input method.
type TextInputSpec struct {
	// Caret is the caret rectangle in content coordinates (logical), so
	// the candidate window can sit next to it.
	CaretX, CaretY, CaretW, CaretH float64
	// Surrounding is text around the caret (it is cut to 4000 bytes),
	// with the caret and selection anchor as byte offsets into it.
	Surrounding    string
	Cursor, Anchor int
	Multiline      bool
	Password       bool // input methods should not learn or predict
	// Terminal says that the field is a terminal, where capitals, spelling
	// and prediction are in the way and an on-screen keyboard is best with
	// keys such as Tab and Ctrl. Only Wayland passes it on. Password wins
	// over it.
	Terminal bool
}

// Target returns the window the event is for (Event).
func (e IMEEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e DropEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e DragEndEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e CloseEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e ResizeEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e ScaleEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e FocusEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e StateEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e KeyEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e TextEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e PointerEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e ButtonEvent) Target() *Window { return e.Window }

// Target returns the window the event is for (Event).
func (e ScrollEvent) Target() *Window { return e.Window }

// Mods is a set of modifier keys.
type Mods uint8

// Mods values.
const (
	ModShift Mods = 1 << iota
	ModCtrl
	ModAlt
	ModSuper
	ModCapsLock
	ModNumLock
)

// Has reports whether all of m2 are in m.
func (m Mods) Has(m2 Mods) bool { return m&m2 == m2 }

// Cursor is a pointer shape: one of the standard shapes below, or a
// picture made with App.NewCursor.
type Cursor uint8

// Cursor values.
const (
	CursorDefault Cursor = iota
	CursorText
	CursorPointer // a hand, for links
	CursorCrosshair
	CursorMove
	CursorWait
	CursorNotAllowed
	CursorResizeEW
	CursorResizeNS
	CursorResizeNESW
	CursorResizeNWSE
	CursorHidden

	// The rest of the CSS cursor shapes. Where the platform has no such
	// shape, a near one is shown: see "Pointer shapes" in the package
	// documentation.
	CursorHelp         // help on what is under the pointer: a question mark
	CursorContextMenu  // a context menu can be opened here
	CursorProgress     // busy, but the app still takes input (CursorWait: it does not)
	CursorCell         // selects cells of a table
	CursorVerticalText // selects vertical text
	CursorAlias        // a drop would make a link or shortcut
	CursorCopy         // a drop would copy
	CursorNoDrop       // nothing can be dropped here
	CursorGrab         // an open hand: this can be dragged
	CursorGrabbing     // a closed hand: this is being dragged
	CursorAllScroll    // scrolls in every direction
	CursorResizeCol    // drags a column's edge
	CursorResizeRow    // drags a row's edge
	CursorResizeN      // drags the top edge
	CursorResizeE      // drags the right edge
	CursorResizeS      // drags the bottom edge
	CursorResizeW      // drags the left edge
	CursorResizeNE     // drags the top right corner
	CursorResizeNW     // drags the top left corner
	CursorResizeSE     // drags the bottom right corner
	CursorResizeSW     // drags the bottom left corner
	CursorZoomIn
	CursorZoomOut
)
