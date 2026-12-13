package window

import "strconv"

// inputSourceMemo remembers the keyboard input source that was selected
// when a password field limited the sources to Roman ones, so it can be
// selected again when the limit goes, as NSSecureTextField does (#61:
// leaving a password field on macOS left the user on ABC instead of the
// Japanese input method they had before).
//
// It holds no platform code so the rule is tested on every platform;
// the macOS backend passes source identifiers
// (-[NSTextInputContext selectedKeyboardInputSource]).
type inputSourceMemo struct {
	saved string // the source selected before the limit, "" if none
}

// limit records current, the source selected just before the limit is
// put on. An empty current (the source could not be read) records
// nothing.
func (m *inputSourceMemo) limit(current string) { m.saved = current }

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
	m.saved = ""
	if !focused || saved == "" || saved == current {
		return "", false
	}
	return saved, true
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
