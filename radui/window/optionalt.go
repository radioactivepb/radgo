package window

import "runtime"

// OptionAsAlt says which Option keys of a Mac act as Alt instead of
// choosing characters (Window.SetOptionAsAlt).
//
// Experimental: new in 0.7.
type OptionAsAlt uint8

// OptionAsAlt values. Experimental, as OptionAsAlt is.
const (
	// OptionAsAltNone is the default: Option chooses characters, as the
	// keyboard layout says, and starts its dead keys.
	OptionAsAltNone  OptionAsAlt = iota
	OptionAsAltLeft              // the left Option key is Alt
	OptionAsAltRight             // the right Option key is Alt
	OptionAsAltBoth              // both Option keys are Alt
	// OptionAsAltAuto is OptionAsAltBoth while the keyboard layout is a
	// US one (U.S., ABC or U.S. International), whose Option characters
	// few programs miss, and OptionAsAltNone on other layouts, where
	// Option is needed for characters such as @ or brackets.
	OptionAsAltAuto
)

// SetOptionAsAlt makes Option keys act as Alt while the window has the
// keyboard, for programs such as terminals that send Alt combinations on.
// A press with such an Option held arrives as a KeyEvent with ModAlt and
// no TextEvent: the input method does not see it, so Option+E starts no
// dead key, and KeyLayout.Typed is the character without Option. Releases
// and the Option key's own events are as ever.
//
// It reports whether the system has Option keys: macOS only. Elsewhere,
// and on a closed window, it does nothing and returns false. On a popup
// it applies to the window the popup belongs to.
//
// Experimental: new in 0.7.
func (w *Window) SetOptionAsAlt(o OptionAsAlt) bool {
	t := w.Toplevel()
	if w.closed || t.closed || runtime.GOOS != "darwin" {
		return false
	}
	t.optionAsAlt = o
	return true
}

// The bits of a Mac key event's modifierFlags that say which Option key
// is held (NX_DEVICELALTKEYMASK, NX_DEVICERALTKEYMASK).
const (
	deviceLeftOption  = 0x20
	deviceRightOption = 0x40
)

// acts reports whether the Option held for a key press is Alt. left and
// right say which Option keys are held; usLayout is asked only for
// OptionAsAltAuto.
func (o OptionAsAlt) acts(left, right bool, usLayout func() bool) bool {
	if !left && !right {
		return false
	}
	switch o {
	case OptionAsAltLeft:
		return left
	case OptionAsAltRight:
		return right
	case OptionAsAltBoth:
		return true
	case OptionAsAltAuto:
		return usLayout()
	}
	return false
}

// usLayoutID reports whether the macOS keyboard layout with this input
// source ID is a US one.
func usLayoutID(id string) bool {
	switch id {
	case "com.apple.keylayout.US", "com.apple.keylayout.ABC", "com.apple.keylayout.USInternational-PC":
		return true
	}
	return false
}
