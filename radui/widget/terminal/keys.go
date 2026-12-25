package terminal

import (
	"unicode"

	"git.radon.win/radon/radgo/radlib/text/vt"
	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal/keymap"
	"git.radon.win/radon/radgo/radui/window"
)

// encodeNav returns what a keypad key that navigates sends in modes m.
func encodeNav(e *widget.KeyEvent, m vt.Modes) []byte {
	nav, mods := keymap.Nav(e.Key, e.Mods)
	if m.KeyFlags != 0 {
		k := keys.KittyKey(nav, mods)
		if e.Repeat {
			k.Event = keys.Repeat
		}
		if b, ok := keys.EncodeKitty(k, m.KeyFlags); ok {
			return b
		}
	}
	return keys.Encode(nav, mods, keys.Modes{AppCursor: m.AppCursor, Newline: m.Newline})
}

// codeOf returns the key k as package keys has it, or 0 for a key that
// never sends anything here: the app may have a use for these three.
func codeOf(k window.Key) keys.Code {
	switch k {
	case window.KeyMenu, window.KeyPrintScreen, window.KeyPause:
		return 0
	}
	return keymap.Code(k)
}

// onKeypad reports whether k is a key of the keypad.
func onKeypad(k window.Key) bool { return k >= window.KeyKP0 && k <= window.KeyKPEqual }

// navigates reports whether k is a key of the keypad that navigates with
// Num Lock off.
func navigates(k window.Key) bool {
	c := keymap.Code(k)
	return c.Nav() != c
}

// typesText reports whether code is a key that types a character
// (letters, digits, punctuation, space): its text comes from the
// TextEvent that follows, in the user's layout, unless Ctrl or Alt
// make it a shortcut.
func typesText(code keys.Code) bool {
	return keys.USRune(code) != 0
}

// isChar reports whether e's Layout tells the character the key types. The
// keypad's keys have codes of their own.
func isChar(e *widget.KeyEvent) bool {
	return !onKeypad(e.Key) && (e.Layout.Plain != 0 || e.Layout.Typed != 0)
}

// charMods returns the modifiers of a character key that make it a
// shortcut or that programs are told about: without the Ctrl and Alt of
// AltGr on Windows when they chose the character, and without the Option
// that types on macOS.
func charMods(e *widget.KeyEvent, macOptionText bool) keys.Mods {
	mods := keymap.Mods(e.Mods &^ (e.Layout.Consumed &^ (window.ModShift | window.ModCapsLock)))
	if macOptionText {
		mods.Alt = false
	}
	return mods
}

// charKitty returns a character key for the kitty protocol.
func charKitty(e *widget.KeyEvent, mods keys.Mods) keys.Key {
	l := e.Layout
	k := keys.Key{Code: unicode.ToLower(l.Plain), Shifted: l.Shifted, Base: keys.USRune(codeOf(l.Position)), Mods: mods}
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
	if b := keys.EncodeRune(r, mods); b != nil {
		return b, true
	}
	// Ctrl with a character that has no control code. A letter of another
	// script stands for the one that shortcuts take it for: that of the
	// user's Latin layout, or in its place on a US keyboard, so Ctrl+C works
	// on a Russian layout. The others, "ü" too, are sent as they are.
	us := codeOf(e.Key)
	if us == 0 {
		us = codeOf(l.Position)
	}
	if us != 0 && !unicode.Is(unicode.Latin, r) && r >= 0x80 &&
		(unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r)) {
		return keys.Encode(us, mods, keys.Modes{}), true
	}
	return keys.EncodeRune(r, keys.Mods{Alt: mods.Alt}), true
}

// encodeKey returns what a key press sends to a program in modes m, and
// whether the TextEvent the press makes should be dropped because the
// bytes already stand for it. nil with drop false means the press is
// left to its TextEvent (plain typing) or sends nothing.
func encodeKey(e *widget.KeyEvent, m vt.Modes, macOptionText bool) (out []byte, drop bool) {
	if isChar(e) {
		return encodeChar(e, m, macOptionText)
	}
	code := codeOf(e.Key)
	if code == 0 {
		return nil, false
	}
	mods := keymap.Mods(e.Mods)
	if macOptionText {
		mods.Alt = false // Option types characters on macOS
	}
	text := typesText(code)
	keypad := onKeypad(e.Key)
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
		if b := keys.EncodeKeypad(code, mods, km); b != nil {
			return b, true
		}
	}
	if text && !mods.Ctrl && !mods.Alt {
		return nil, false // the TextEvent types it
	}
	if m.ModifyOtherKeys > 0 && (mods.Ctrl || mods.Alt || mods.Shift) {
		r := keys.USRune(code)
		switch code {
		case keys.KeyEnter:
			r = 13
		case keys.KeyTab:
			r = 9
		case keys.KeyEscape:
			r = 27
		case keys.KeyBackspace:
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
