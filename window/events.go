package window

// Event is any event delivered by App.Poll. Each event names the window it
// concerns.
type Event interface {
	Target() *Window
}

// CloseEvent means the user asked to close the window. The window stays
// open until Close is called.
type CloseEvent struct{ Window *Window }

// ResizeEvent reports a new content size. Width and Height are logical;
// FramebufferWidth and FramebufferHeight are device pixels.
type ResizeEvent struct {
	Window                              *Window
	Width, Height                       int
	FramebufferWidth, FramebufferHeight int
}

// ScaleEvent reports a new HiDPI scale.
type ScaleEvent struct {
	Window *Window
	Scale  float64
}

// FocusEvent reports gaining or losing keyboard focus.
type FocusEvent struct {
	Window  *Window
	Focused bool
}

// WindowState is how the window manager is showing a window.
type WindowState struct {
	Maximized  bool
	Fullscreen bool
	Tiled      bool // docked against screen edges by a tiling layout
	Minimized  bool // macOS only: Wayland does not report it
}

// StateEvent reports that the window's state changed, by the user or
// after SetMaximized, SetFullscreen or Minimize.
type StateEvent struct {
	Window *Window
	State  WindowState
}

// KeyEvent reports a key press, release or auto-repeat. Keys still down
// when the window loses focus are reported released before the
// FocusEvent, and a release whose press happened before the window had
// focus is not reported.
type KeyEvent struct {
	Window *Window
	// Key is the logical key for the current layout (what is printed on
	// the key), or KeyUnknown.
	Key Key
	// Code is the platform's physical key code (evdev code on Linux,
	// virtual key code on macOS, scan code on Windows with 0x100 added
	// for extended keys), stable across layouts.
	Code    uint32
	Pressed bool
	Repeat  bool
	Mods    Mods
}

// TextEvent carries text typed by a key press, after layout, modifiers
// and dead keys are applied. Control characters are not included.
type TextEvent struct {
	Window *Window
	Text   string
}

// PointerEvent reports pointer motion, entry and exit. X and Y are logical
// coordinates relative to the content's top-left corner.
type PointerEvent struct {
	Window *Window
	Kind   PointerKind
	X, Y   float64
	Mods   Mods
}

// PointerKind distinguishes pointer events.
type PointerKind uint8

// PointerKind values.
const (
	PointerMove PointerKind = iota
	PointerEnter
	PointerLeave
)

// ButtonEvent reports a mouse button press or release. Every press the
// app sees is followed by a release, even when the window system ends a
// drag without one (another client grabbing the pointer, a workspace
// switch): the window then reports the release itself, at the last known
// position, before the PointerLeave.
type ButtonEvent struct {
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

// ScrollEvent reports scrolling. DX and DY are in lines (one wheel notch
// is 1); positive DY scrolls down, positive DX right. Precise is true for
// touchpads and other smooth sources, whose deltas can be fractional.
type ScrollEvent struct {
	Window  *Window
	DX, DY  float64
	Precise bool
	X, Y    float64
	Mods    Mods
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
type DropEvent struct {
	Window *Window
	Kind   DropKind
	X, Y   float64
	Mimes  []string // DropEnter
	Mime   string   // DropDrop
	Data   []byte   // DropDrop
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
type DragEndEvent struct {
	Window *Window
	Action DragAction
}

// IMEEvent is an update from an input method (IBus, Fcitx, the macOS
// text system): delete DeleteBefore and DeleteAfter bytes around the
// caret, insert Commit at it, then show Preedit, uncommitted, at the
// caret. Only windows that called EnableTextInput get them; typed text
// the input method does not handle still arrives as TextEvent.
type IMEEvent struct {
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

// Cursor is a standard pointer shape.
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
)
