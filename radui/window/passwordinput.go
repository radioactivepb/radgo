package window

import "strconv"

// inputSourceMemo remembers the keyboard input source that was selected
// when a password field limited the sources to Roman ones, so it can be
// selected again when the limit goes, as NSSecureTextField does (#61:
// leaving a password field on macOS left the user on ABC instead of the
// Japanese input method they had before).
//
// It holds no platform code so the rule is tested on every platform;
// the macOS backend passes source identifiers (Text Input Sources'
// kTISPropertyInputSourceID).
type inputSourceMemo struct {
	saved string // the source selected before the limit, "" if none
	// check is the source selected again by the last lift, checked once
	// more at the next poll (recheck): the system may switch sources
	// after the call that lifted the limit returns.
	check string
}

// limit records current, the source selected just before the limit is
// put on. An empty current (the source could not be read) records
// nothing. A field entered again before the check of the last lift ran
// keeps that source: the system may not have switched back to it yet,
// and recording ABC would lose it.
func (m *inputSourceMemo) limit(current string) {
	if m.check != "" {
		current = m.check
		m.check = ""
	}
	m.saved = current
}

// lift forgets the recorded source and returns it when it should be
// selected again: one was recorded, the system did not leave it selected
// (it switched to a Roman source when the limit went on), and focused
// is set.
//
// focused says the window is the key window of the active app. The
// selected input source is shared by every window (and, with the default
// setting, every app), so a window without the keyboard must not select
// one: the user may have picked another source in the window or app
// they moved to since (a background window closed by the app, or a
// password field left by clicking another window). Then the recorded
// source is only forgotten.
func (m *inputSourceMemo) lift(current string, focused bool) (restore string, ok bool) {
	saved := m.saved
	m.saved, m.check = "", ""
	if !focused || saved == "" || saved == current {
		return "", false
	}
	m.check = saved
	return saved, true
}

// recheck runs once at the poll after a lift that selected a source:
// if the system has switched away from it since (and the window still
// has the keyboard), it is returned to be selected again. Either way the
// check is done.
func (m *inputSourceMemo) recheck(current string, focused bool) (restore string, ok bool) {
	c := m.check
	m.check = ""
	if !focused || c == "" || c == current {
		return "", false
	}
	return c, true
}

// inputSourceSys is what the password field rule needs from the system.
// The macOS backend implements it with Text Input Sources, the view's
// NSTextInputContext and secure event input; tests use a fake.
type inputSourceSys interface {
	current() string        // ID of the selected keyboard input source, "" if unknown
	selectSource(id string) // selects the source with this ID
	romanOnly(on bool)      // limits the field's input sources to Roman ones, or lifts the limit
	updateSecure()          // brings secure event input up to date with the new spec
	focused() bool          // the window is the key window of the active app
}

// passwordChanged applies a change between a password spec and a plain
// spec (or none) in the order macOS needs.
//
// Entering: the selected source is recorded before anything can switch
// it, then the Roman-only limit, then secure event input.
//
// Leaving: the limit is lifted and secure event input released before
// the recorded source is selected again. While secure event input is on
// the system keeps a Roman source selected, so selecting the input
// method first doesn't stick (#61, Mac smoke M5: Japanese was not
// restored when the restore ran before secure input was released).
func (m *inputSourceMemo) passwordChanged(sys inputSourceSys, password bool) {
	if password {
		m.limit(sys.current())
		sys.romanOnly(true)
		sys.updateSecure()
		return
	}
	sys.romanOnly(false)
	sys.updateSecure()
	if src, ok := m.lift(sys.current(), sys.focused()); ok {
		sys.selectSource(src)
	}
}

// poll runs the recheck of the last lift, if one is due.
func (m *inputSourceMemo) poll(sys inputSourceSys) {
	if m.check == "" {
		return
	}
	if src, ok := m.recheck(sys.current(), sys.focused()); ok {
		sys.selectSource(src)
	}
}

// imeDebugText is what RADUI_COCOA_DEBUG prints for the text of an input
// method call. In a password field only the length is printed, so the
// debug log never holds a password typed through the character palette,
// dictation or an input method (#81).
func imeDebugText(text, class string, password bool) string {
	if password {
		return "<" + strconv.Itoa(len([]rune(text))) + " chars hidden in password field>"
	}
	return text + " (" + class + ")"
}

// imeGate tracks whether the platform input method is attached to a
// window (Windows: ImmAssociateContextEx, #50 and #159). As on Wayland
// and macOS, it is attached only while a text field has text input on,
// and never for a password field, as a native ES_PASSWORD edit control
// keeps it out: then no input method composes, shows or learns the
// password. The zero value is detached, as a new window starts. It holds
// no platform code so the rule is tested on every platform.
type imeGate struct {
	on bool // the input method is attached
}

// set records spec, the field EnableTextInput describes (nil when text
// input is off), and reports whether the input method must now be
// attached (on) and whether that differs from before (change).
func (g *imeGate) set(spec *TextInputSpec) (on, change bool) {
	on = spec != nil && !spec.Password
	change = on != g.on
	g.on = on
	return on, change
}
