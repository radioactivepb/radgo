package window

import (
	"strings"
	"unicode"
)

// imeModeKey reports whether a press of the macOS virtual key code is one
// of the input mode keys of a Japanese keyboard, Eisu (kVK_JIS_Eisu) or
// Kana (kVK_JIS_Kana), without Control, Option or Command, which could
// make it a key equivalent.
func imeModeKey(code uint16, mods Mods) bool {
	return (code == 0x66 || code == 0x68) && mods&(ModCtrl|ModAlt|ModSuper) == 0
}

// imeKeyEnds decides what a key press that ended a macOS composition of
// marked text gives, when the text system answered it with commit. command
// reports that it also handed the key back as a command (insertNewline:
// and the like), and erase that the key is Backspace.
//
// After a dead key the text system inserts what the next key types
// together with the accent, control characters included: Option+E and
// Return give "´\r". A control character is no text, so it is cut off and
// the key press itself is reported after the commit (pass). Backspace only
// takes the accent back: nothing is committed and the press is used up, as
// the user has only seen marked text go.
func imeKeyEnds(marked, commit string, command, erase bool) (text string, pass bool) {
	text = strings.TrimRightFunc(commit, unicode.IsControl)
	pass = command || text != commit
	if erase && pass && text == marked {
		return "", false
	}
	return text, pass
}
