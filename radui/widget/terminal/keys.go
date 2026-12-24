package terminal

import (
	"unicode"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// evdev maps radui's logical keys to the Linux evdev codes package
// vt/keys encodes. Keys not here (KeyMenu, Print Screen, Pause) send
// nothing.
var evdev = [...]uint32{
	window.KeyEscape: 1, window.Key1: 2, window.Key2: 3, window.Key3: 4, window.Key4: 5,
	window.Key5: 6, window.Key6: 7, window.Key7: 8, window.Key8: 9, window.Key9: 10, window.Key0: 11,
	window.KeyMinus: 12, window.KeyEqual: 13, window.KeyBackspace: 14, window.KeyTab: 15,
	window.KeyQ: 16, window.KeyW: 17, window.KeyE: 18, window.KeyR: 19, window.KeyT: 20,
	window.KeyY: 21, window.KeyU: 22, window.KeyI: 23, window.KeyO: 24, window.KeyP: 25,
	window.KeyLeftBracket: 26, window.KeyRightBracket: 27, window.KeyEnter: 28, window.KeyLeftCtrl: 29,
	window.KeyA: 30, window.KeyS: 31, window.KeyD: 32, window.KeyF: 33, window.KeyG: 34,
	window.KeyH: 35, window.KeyJ: 36, window.KeyK: 37, window.KeyL: 38, window.KeySemicolon: 39,
	window.KeyApostrophe: 40, window.KeyGrave: 41, window.KeyLeftShift: 42, window.KeyBackslash: 43,
	window.KeyZ: 44, window.KeyX: 45, window.KeyC: 46, window.KeyV: 47, window.KeyB: 48,
	window.KeyN: 49, window.KeyM: 50, window.KeyComma: 51, window.KeyPeriod: 52, window.KeySlash: 53,
	window.KeyRightShift: 54, window.KeyKPMultiply: 55, window.KeyLeftAlt: 56, window.KeySpace: 57,
	window.KeyCapsLock: 58, window.KeyF1: 59, window.KeyF2: 60, window.KeyF3: 61, window.KeyF4: 62,
	window.KeyF5: 63, window.KeyF6: 64, window.KeyF7: 65, window.KeyF8: 66, window.KeyF9: 67,
	window.KeyF10: 68, window.KeyNumLock: 69, window.KeyScrollLock: 70,
	window.KeyKP7: 71, window.KeyKP8: 72, window.KeyKP9: 73, window.KeyKPSubtract: 74,
	window.KeyKP4: 75, window.KeyKP5: 76, window.KeyKP6: 77, window.KeyKPAdd: 78,
	window.KeyKP1: 79, window.KeyKP2: 80, window.KeyKP3: 81, window.KeyKP0: 82, window.KeyKPDecimal: 83,
	window.KeyF11: 87, window.KeyF12: 88, window.KeyKPEnter: 96, window.KeyRightCtrl: 97,
	window.KeyKPDivide: 98, window.KeyRightAlt: 100, window.KeyHome: 102, window.KeyUp: 103,
	window.KeyPageUp: 104, window.KeyLeft: 105, window.KeyRight: 106, window.KeyEnd: 107,
	window.KeyDown: 108, window.KeyPageDown: 109, window.KeyInsert: 110, window.KeyDelete: 111,
	window.KeyKPEqual: 117, window.KeyLeftSuper: 125, window.KeyRightSuper: 126,
	window.KeyF13: 183, window.KeyF14: 184, window.KeyF15: 185, window.KeyF16: 186,
	window.KeyF17: 187, window.KeyF18: 188, window.KeyF19: 189, window.KeyF20: 190,
	window.KeyF21: 191, window.KeyF22: 192, window.KeyF23: 193, window.KeyF24: 194,
}

// keypadSym maps keypad keys to their X11 keysyms, for EncodeKeypad.
var keypadSym = map[window.Key]uint32{
	window.KeyKP0: 0xffb0, window.KeyKP1: 0xffb1, window.KeyKP2: 0xffb2, window.KeyKP3: 0xffb3,
	window.KeyKP4: 0xffb4, window.KeyKP5: 0xffb5, window.KeyKP6: 0xffb6, window.KeyKP7: 0xffb7,
	window.KeyKP8: 0xffb8, window.KeyKP9: 0xffb9, window.KeyKPDecimal: 0xffae, window.KeyKPDivide: 0xffaf,
	window.KeyKPMultiply: 0xffaa, window.KeyKPSubtract: 0xffad, window.KeyKPAdd: 0xffab,
	window.KeyKPEnter: 0xff8d, window.KeyKPEqual: 0xffbd,
}

// keypadNav is what the keypad's digits and decimal key are without Num
// Lock: the evdev code of the navigation key they stand for (0 for KP5,
// which has none) and their kitty code.
var keypadNav = map[window.Key]struct {
	code  uint32
	kitty rune
}{
	window.KeyKP0: {keys.KeyInsert, keys.KittyKPInsert}, window.KeyKP1: {keys.KeyEnd, keys.KittyKPEnd},
	window.KeyKP2: {keys.KeyDown, keys.KittyKPDown}, window.KeyKP3: {keys.KeyPageDown, keys.KittyKPPageDown},
	window.KeyKP4: {keys.KeyLeft, keys.KittyKPLeft}, window.KeyKP5: {0, keys.KittyKPBegin},
	window.KeyKP6: {keys.KeyRight, keys.KittyKPRight}, window.KeyKP7: {keys.KeyHome, keys.KittyKPHome},
	window.KeyKP8: {keys.KeyUp, keys.KittyKPUp}, window.KeyKP9: {keys.KeyPageUp, keys.KittyKPPageUp},
	window.KeyKPDecimal: {keys.KeyDelete, keys.KittyKPDelete},
}

// encodeNav returns what a keypad key that navigates sends in modes m.
func encodeNav(e *widget.KeyEvent, m vt.Modes) []byte {
	nav, mods := keypadNav[e.Key], navMods(e.Mods)
	if m.KeyFlags != 0 {
		k := keys.Key{Code: nav.kitty, Mods: mods}
		if e.Repeat {
			k.Event = keys.Repeat
		}
		if b, ok := keys.EncodeKitty(k, m.KeyFlags); ok {
			return b
		}
	}
	if nav.code == 0 {
		if m.AppCursor {
			return []byte("\x1bOE")
		}
		return []byte("\x1b[E")
	}
	return keys.Encode(nav.code, mods, keys.Modes{AppCursor: m.AppCursor, Newline: m.Newline})
}

// navMods converts the modifiers of a keypad key that navigates. With Num
// Lock on it does so because Shift is held: that Shift chose the key and
// is no part of what the program gets.
func navMods(m window.Mods) keys.Mods {
	if m.Has(window.ModNumLock) {
		m &^= window.ModShift
	}
	return keyMods(m)
}

// evdevOf returns the evdev code of k, or 0.
func evdevOf(k window.Key) uint32 {
	if int(k) < len(evdev) {
		return evdev[k]
	}
	return 0
}

// keyMods converts radui modifiers. macOS's Command key is Super.
func keyMods(m window.Mods) keys.Mods {
	return keys.Mods{
		Shift: m.Has(window.ModShift), Ctrl: m.Has(window.ModCtrl), Alt: m.Has(window.ModAlt),
		Super: m.Has(window.ModSuper), Caps: m.Has(window.ModCapsLock), Num: m.Has(window.ModNumLock),
	}
}

// typesText reports whether code is a key that types a character
// (letters, digits, punctuation, space): its text comes from the
// TextEvent that follows, in the user's layout, unless Ctrl or Alt
// make it a shortcut.
func typesText(code uint32) bool {
	return keys.USRune(code) != 0
}

// isChar reports whether e's Layout tells the character the key types. The
// keypad's keys have codes of their own.
func isChar(e *widget.KeyEvent) bool {
	_, keypad := keypadSym[e.Key]
	return !keypad && (e.Layout.Plain != 0 || e.Layout.Typed != 0)
}

// charMods returns the modifiers of a character key that make it a
// shortcut or that programs are told about: without the Ctrl and Alt of
// AltGr on Windows when they chose the character, and without the Option
// that types on macOS.
func charMods(e *widget.KeyEvent, macOptionText bool) keys.Mods {
	mods := keyMods(e.Mods &^ (e.Layout.Consumed &^ (window.ModShift | window.ModCapsLock)))
	if macOptionText {
		mods.Alt = false
	}
	return mods
}

// charKitty returns a character key for the kitty protocol.
func charKitty(e *widget.KeyEvent, mods keys.Mods) keys.Key {
	l := e.Layout
	k := keys.Key{Code: unicode.ToLower(l.Plain), Shifted: l.Shifted, Base: keys.USRune(evdevOf(l.Position)), Mods: mods}
	if l.Plain == 0 {
		k.Code = unicode.ToLower(l.Typed)
	}
	if e.Repeat {
		k.Event = keys.Repeat
	}
	return k
}

// encodeChar is encodeKey for a key whose Layout tells its character.
func encodeChar(e *widget.KeyEvent, m vt.Modes, macOptionText bool) (out []byte, drop bool) {
	l, mods := e.Layout, charMods(e, macOptionText)
	if !mods.Ctrl && !mods.Alt && !mods.Super && m.KeyFlags&vt.KeyAllAsEscapes == 0 {
		return nil, false // plain typing: the TextEvent has it
	}
	if m.KeyFlags != 0 {
		if b, ok := keys.EncodeKitty(charKitty(e, mods), m.KeyFlags); ok {
			return b, true
		}
	}
	if !mods.Ctrl && !mods.Alt {
		return nil, false
	}
	r := l.Typed
	if macOptionText { // Ctrl and Option: Ctrl's character is the plain one
		if r = l.Plain; mods.Shift {
			r = l.Shifted
		}
	}
	if r == 0 {
		return nil, false // a dead key
	}
	if b := keys.EncodeModifyOther(r, mods, m.ModifyOtherKeys); b != nil {
		return b, true
	}
	if b := keys.EncodeRune(r, mods.Ctrl, mods.Alt); b != nil {
		return b, true
	}
	// Ctrl with a character that has no control code. A letter of another
	// script stands for the one that shortcuts take it for: that of the
	// user's Latin layout, or in its place on a US keyboard, so Ctrl+C works
	// on a Russian layout. The others, "ü" too, are sent as they are.
	us := evdevOf(e.Key)
	if us == 0 {
		us = evdevOf(l.Position)
	}
	if us != 0 && !unicode.Is(unicode.Latin, r) && r >= 0x80 &&
		(unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r)) {
		return keys.Encode(us, mods, keys.Modes{}), true
	}
	return keys.EncodeRune(r, false, mods.Alt), true
}

// encodeKey returns what a key press sends to a program in modes m, and
// whether the TextEvent the press makes should be dropped because the
// bytes already stand for it. nil with drop false means the press is
// left to its TextEvent (plain typing) or sends nothing.
func encodeKey(e *widget.KeyEvent, m vt.Modes, macOptionText bool) (out []byte, drop bool) {
	if isChar(e) {
		return encodeChar(e, m, macOptionText)
	}
	code := evdevOf(e.Key)
	if code == 0 {
		return nil, false
	}
	mods := keyMods(e.Mods)
	if macOptionText {
		mods.Alt = false // Option types characters on macOS
	}
	text := typesText(code)
	sym, keypad := keypadSym[e.Key]
	// Application keypad mode counts only without Num Lock, as in xterm:
	// with it the keypad types, or vim, which turns the mode on, would move
	// when a number is typed. A Mac's keypad has no Num Lock and always
	// types.
	appKeypad := keypad && m.AppKeypad && !mods.Num && !isMac
	// Under the kitty protocol a keypad key is left to its TextEvent too:
	// the decimal key types "," in many layouts. (View.key has taken the
	// presses that navigate.)
	types := !appKeypad || m.KeyFlags&(vt.KeyDisambiguate|vt.KeyEventTypes) != 0
	if text && types && !mods.Ctrl && !mods.Alt && !mods.Super && m.KeyFlags&vt.KeyAllAsEscapes == 0 {
		return nil, false // plain typing: the TextEvent has the layout's character
	}
	if m.KeyFlags != 0 {
		k := keys.KittyKey(code, mods)
		k.Shifted, k.Base = 0, 0 // not known without a KeyLayout
		if e.Repeat {
			k.Event = keys.Repeat
		}
		if b, ok := keys.EncodeKitty(k, m.KeyFlags); ok {
			return b, text
		}
	}
	if keys.IsModifier(code) {
		return nil, false
	}
	km := keys.Modes{AppCursor: m.AppCursor, AppKeypad: appKeypad, Newline: m.Newline}
	if appKeypad {
		if b := keys.EncodeKeypad(sym, mods, km); b != nil {
			return b, true
		}
	}
	if text && !mods.Ctrl && !mods.Alt {
		return nil, false // the TextEvent types it
	}
	if m.ModifyOtherKeys > 0 && (mods.Ctrl || mods.Alt || mods.Shift) {
		r := keys.USRune(code)
		switch code {
		case 28:
			r = 13
		case 15:
			r = 9
		case 1:
			r = 27
		case 14:
			r = 127
		}
		if r != 0 {
			if mods.Shift && r >= 'a' && r <= 'z' {
				r -= 'a' - 'A'
			}
			if b := keys.EncodeModifyOther(r, mods, m.ModifyOtherKeys); b != nil {
				return b, text
			}
		}
	}
	return keys.Encode(code, mods, km), text
}
