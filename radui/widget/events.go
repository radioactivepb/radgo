package widget

import (
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Event is any input a widget can receive: *PointerEvent, *KeyEvent,
// *TextEvent or *FocusEvent. Events are pointers so that a handler can
// see positions in its own coordinates as the event bubbles.
type Event interface{ isEvent() }

// PointerKind distinguishes pointer events.
type PointerKind uint8

const (
	PointerMove   PointerKind = iota // the pointer moved over the widget (or anywhere, during a capture)
	PointerEnter                     // the pointer came over the widget
	PointerLeave                     // the pointer left the widget
	PointerDown                      // a button went down
	PointerUp                        // a button went up
	PointerScroll                    // wheel or touchpad scroll; see Scroll
	PointerCancel                    // a capture ended without a release (the widget was removed, or the press became a scroll or a drag)
	// PointerScrollEnd says that fingers left the touchpad: a widget that
	// scrolls on by itself (kinetic scrolling) starts then, unless
	// Momentum is set. It has no Scroll, and widgets that do not scroll
	// on ignore it. It goes to the widget that took the scroll and, if
	// that one does not use it, up through its parents. Where it comes is
	// as for window.ScrollEvent's End: never for a wheel, nor on Windows.
	PointerScrollEnd
)

// PointerEvent is pointer input. Pos is in the receiving widget's
// coordinates: (0, 0) is its top left corner.
//
// A finger is the pointer too. In a view that scrolls, its PointerDown
// comes once it is clear that it does not scroll: when it has rested for
// a moment, drags, or lifts, with the PointerUp right after. A swipe
// that then scrolls after all ends the press with a PointerCancel.
type PointerEvent struct {
	// Kind says what happened and Pos where. Button is the button that
	// went down or up (PointerDown and PointerUp), zero otherwise; Mods
	// are the modifier keys held.
	Kind    PointerKind
	Pos     gfx.Point
	Button  window.Button
	Mods    window.Mods
	Clicks  int       // 1 for a single click, 2 for a double click, ... (PointerDown and PointerUp)
	Scroll  gfx.Point // lines to scroll, positive right and down (PointerScroll)
	Precise bool      // Scroll came from a touchpad or other smooth source
	// Time and Momentum are those of the window.ScrollEvent behind a
	// PointerScroll or PointerScrollEnd: Time is when it happened, only
	// good for differences and zero where unknown, as for the pans of a
	// touchscreen; Momentum says that the system scrolls on by itself
	// after the fingers left. Zero for other kinds.
	Time     time.Duration
	Momentum bool
}

// KeyEvent is a key press, repeat or release, sent to the focused widget
// and then its ancestors until one handles it. A keypad press that
// navigates (NavKey) and that nothing used is sent a second time, with
// the navigation key.
type KeyEvent struct {
	// Key is the logical key for the current keyboard layout (or
	// window.KeyUnknown) and Code the platform's physical key code, as
	// in window.KeyEvent. Pressed is false for a release; Repeat marks
	// a press repeated while the key is held. Mods are the modifier keys
	// held, Caps Lock and Num Lock included.
	Key     window.Key
	Code    uint32
	Pressed bool
	Repeat  bool
	Mods    window.Mods
	// Layout is what the key means on the active layout beyond Key, as in
	// window.KeyEvent.
	Layout window.KeyLayout
}

// NavKey returns the navigation key that a press of a keypad key stands
// for, such as KeyHome for KeyKP7 with Num Lock off, else e.Key; see
// window.KeyEvent.NavKey. A keypad press that no widget or shortcut used
// is sent again with that Key (see Root.OnKey), so most widgets need no
// NavKey: only one that uses every key it gets does.
func (e *KeyEvent) NavKey() window.Key {
	return window.KeyEvent{Key: e.Key, Pressed: e.Pressed, Mods: e.Mods, Layout: e.Layout}.NavKey()
}

// navEvent returns e as the navigation key it stands for, or nil when it
// stands for none.
func (e *KeyEvent) navEvent() *KeyEvent {
	k := e.NavKey()
	if k == e.Key {
		return nil
	}
	return e.asNav(k)
}

// asNav returns a copy of the keypad event e with Key k. With Num Lock on
// Shift chose the navigation key, and is no part of what the copy says.
func (e *KeyEvent) asNav(k window.Key) *KeyEvent {
	n := *e
	n.Key = k
	if e.Mods.Has(window.ModNumLock) {
		n.Mods &^= window.ModShift
	}
	return &n
}

// TextEvent is typed text, sent like KeyEvent.
type TextEvent struct{ Text string }

// FocusEvent tells a widget it gained or lost keyboard focus. It does
// not bubble.
type FocusEvent struct{ Focused bool }

func (*PointerEvent) isEvent() {}
func (*KeyEvent) isEvent()     {}
func (*TextEvent) isEvent()    {}
func (*FocusEvent) isEvent()   {}

// Shortcut reports whether e is a press (or repeat) of key with exactly
// the modifiers mods, ignoring Caps Lock and Num Lock. Use window.ModPrimary for
// the platform's primary shortcut modifier.
func (e *KeyEvent) Shortcut(mods window.Mods, key window.Key) bool {
	const ignore = window.ModCapsLock | window.ModNumLock
	return e.Pressed && e.Key == key && e.Mods&^ignore == mods
}
