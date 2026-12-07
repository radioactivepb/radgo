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
	// virtual key code on macOS), stable across layouts.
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

func (e CloseEvent) Target() *Window   { return e.Window }
func (e ResizeEvent) Target() *Window  { return e.Window }
func (e ScaleEvent) Target() *Window   { return e.Window }
func (e FocusEvent) Target() *Window   { return e.Window }
func (e KeyEvent) Target() *Window     { return e.Window }
func (e TextEvent) Target() *Window    { return e.Window }
func (e PointerEvent) Target() *Window { return e.Window }
func (e ButtonEvent) Target() *Window  { return e.Window }
func (e ScrollEvent) Target() *Window  { return e.Window }

// Mods is a set of modifier keys.
type Mods uint8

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
