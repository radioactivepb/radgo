package keys

import (
	"cmp"
	"unicode"
	"unicode/utf8"
)

// Key is a key event, with what the key means on the keyboard layout in use.
// What is not known can be left out; USKey makes one without a keyboard.
//
// Experimental: new in 0.7.
type Key struct {
	// Code is the key by what is printed on it, as shortcuts take it: KeyQ is
	// the key that types "q", and on a Russian keyboard the one that does on
	// the user's Latin layout. It is 0 for a key that types something else, as
	// "ü" does. A key of the keypad that navigates now is KeyKPHome and so on:
	// see Code.Nav.
	Code Code
	// Position is the key that is in this place on a US keyboard, or 0 if
	// that is not known.
	Position Code

	// Plain is the character the key types alone, Shifted with Shift, and
	// Typed with all the modifiers held, except those that make it a shortcut
	// (Ctrl, Alt, Super). All are 0 when the layout is not known, and for a key
	// that types none. If only Typed is 0, the key counts as typing Plain, or
	// Shifted with Shift, unless it is Dead.
	Plain, Shifted, Typed rune
	// Dead says that with the modifiers held the key types no character of its
	// own: a dead key, such as Option+E on a Mac. Typed is 0 then.
	Dead bool

	// Text is what the key has typed: empty for a dead key and for one that
	// types nothing, such as Enter. It can be several characters. With Ctrl or
	// Alt it counts only as far as the layout has used them up.
	Text string

	// Mods are the modifiers held, and Used those of them that the layout has
	// used up for Typed or Text: AltGr, which Windows reports as Ctrl and Alt,
	// or a Mac's Option. They make no shortcut. Shift and the locks do not
	// matter in Used.
	Mods, Used Mods

	// Event says whether the key was pressed, repeats, or was released.
	// Releases count only with KittyEventTypes.
	Event Event
}

// USKey returns the press of a key with m held on a US keyboard, with the
// text it types there: for a key that comes from no keyboard, such as one that
// the user has bound to another.
//
// Experimental: new in 0.7.
func USKey(code Code, m Mods) Key {
	k := Key{Code: code, Position: code, Mods: m}
	if p, ok := printable[code]; ok {
		k.Text = string(rune(p.typed(m)))
		if !onKeypad(code) {
			k.Plain, k.Shifted, k.Typed = rune(p[0]), rune(p[1]), rune(p.typed(m))
		}
	}
	return k
}

// Encode returns what a terminal in modes m sends for the key event k, or nil
// if that is nothing.
//
// A key that types sends its Text. If it has none, and neither Ctrl nor Alt is
// held, it sends nothing: a dead key does not, nor one whose character an input
// method has taken. So a front end that gets the text after the key waits for
// it before it calls Encode, until the next key at most.
//
// With Ctrl or Alt it sends what xterm does: a control character, ESC before
// the character, or a sequence with the modifiers in it. Ctrl with a letter of
// another script counts as the Latin letter of the same key, so that Ctrl+C
// works on a Russian keyboard. The keypad has no control characters: Ctrl with
// a key of it that types sends what the key types, as in xterm.
//
// The kitty keyboard protocol (Modes.KittyFlags) comes first where it is on,
// then the application keypad, then the text, then xterm's modifyOtherKeys.
//
// The application keypad (Modes.AppKeypad) is only used without Num Lock, as
// with it the keypad types numbers, also in programs such as vim that turn the
// mode on. The + sends ESC O k then, and so on. The 0 sends ESC O p, but only
// as KeyKP0: from a keyboard without Num Lock it is KeyKPInsert (see Code.Nav),
// which sends what Insert does in this mode too.
func Encode(k Key, m Modes) []byte {
	mods := k.Mods
	mods.Ctrl = mods.Ctrl && !k.Used.Ctrl
	mods.Alt = mods.Alt && !k.Used.Alt
	mods.Super = mods.Super && !k.Used.Super
	shortcut := mods.Ctrl || mods.Alt
	text := typedText(k.Text)
	char := (k.Plain != 0 || k.Typed != 0) && !onKeypad(k.Code)
	_, us := printable[k.Code]
	types := char || us || k.Code == 0

	if f := m.KittyFlags; f&(KittyDisambiguate|KittyEventTypes|KittyAllKeys) != 0 {
		if types && text == "" && !shortcut && !mods.Super && k.Event != Release && f&KittyAllKeys == 0 {
			return nil
		}
		if b, ok := encodeKitty(k.kitty(char, text, mods), f); ok {
			return b
		}
	}
	if k.Event == Release || IsModifier(k.Code) {
		return nil
	}
	if b := encodeKeypad(k.Code, mods, m); b != nil {
		return b
	}
	if types && !shortcut {
		return bytesOrNil(text)
	}
	if mods.Ctrl && onKeypad(k.Code) {
		// Not the control character of the same key in the main block: for
		// the 4 that is ^\, which ends a program.
		if text != "" && !mods.Alt {
			return []byte(text)
		}
		r := cmp.Or(k.Typed, k.Plain, USRune(k.Code))
		return encodeRune(r, Mods{Alt: mods.Alt})
	}

	r := k.Typed
	if r == 0 && !k.Dead || k.Used.Alt && k.Mods.Alt && mods.Ctrl && k.Plain != 0 {
		// Typed is not known, or it is Ctrl and a Mac's Option: that is Ctrl
		// with the character without Option.
		r = k.plain()
	}
	if !char {
		switch k.Code {
		case KeyEnter:
			r = '\r'
		case KeyTab:
			r = '\t'
		case KeyEscape:
			r = 0x1b
		case KeyBackspace:
			r = 0x7f
		default:
			if r = USRune(k.Code); mods.Shift {
				r = unicode.ToUpper(r)
			}
		}
	} else if r == 0 {
		return bytesOrNil(text) // a dead key
	}
	if b := encodeModifyOther(r, mods, m.ModifyOtherKeys); b != nil {
		return b
	}
	if !char {
		return legacy(k.Code, mods, m)
	}
	if b := encodeRune(r, mods); b != nil {
		return b
	}
	// Ctrl with a character that has no control code. A letter of another
	// script stands for the key that shortcuts take it for, or for the one in
	// its place on a US keyboard. The others, "ü" too, are sent as they are.
	if r >= 0x80 && !unicode.Is(unicode.Latin, r) && (unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r)) {
		for _, c := range []Code{k.Code, k.Position} {
			if c != 0 {
				return legacy(c, mods, Modes{})
			}
		}
	}
	return encodeRune(r, Mods{Alt: mods.Alt})
}

func bytesOrNil(text string) []byte {
	if text == "" {
		return nil
	}
	return []byte(text)
}

// plain returns the character of k with Shift and Caps Lock as they are and no
// other modifier.
func (k Key) plain() rune {
	up := k.Mods.Shift
	if k.Mods.Caps && unicode.IsLetter(k.Plain) {
		up = !up
	}
	if up && k.Shifted != 0 {
		return k.Shifted
	}
	return k.Plain
}

// kitty returns k for the kitty keyboard protocol. char says that its
// characters are known, text and mods are what counts of its own.
func (k Key) kitty(char bool, text string, mods Mods) kittyKey {
	if mods.Ctrl || mods.Alt || mods.Super {
		text = ""
	}
	out := kittyKey{Text: text, Mods: mods, Event: k.Event}
	r, n := utf8.DecodeRuneInString(text)
	one := text != "" && n == len(text) && r != utf8.RuneError
	switch {
	case char:
		if out.Code = unicode.ToLower(k.Plain); out.Code == 0 {
			out.Code = unicode.ToLower(k.Typed)
		}
		out.Shifted, out.Base = k.Shifted, USRune(k.Position)
	case k.Code == KeyKPDecimal && text == ",":
		out.Code = kittyKPSeparator
	default:
		out.Code = kittyCode(k.Code)
		if one && k.Code != 0 && !kittyFunctional(out.Code) {
			out.Code = unicode.ToLower(r) // on a layout that is not known
		}
	}
	return out
}

// onKeypad reports whether c is a key of the keypad that types.
func onKeypad(c Code) bool {
	_, app := keypadApp[c]
	return app && c != KeyKPEnter
}
