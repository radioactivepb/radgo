// Package keymap turns the key events of package window into those that
// radlib/text/vt/keys encodes for the program in a terminal.
//
// It is for terminals that take their keys from a window themselves.
// Package terminal has a widget that does all of it.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
//
// It is what RadTerm takes its keys with, on Linux, macOS and Windows.
package keymap

import (
	"runtime"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/window"
)

var codes = [...]keys.Code{
	window.KeyEscape: keys.KeyEscape, window.Key1: keys.Key1, window.Key2: keys.Key2, window.Key3: keys.Key3, window.Key4: keys.Key4,
	window.Key5: keys.Key5, window.Key6: keys.Key6, window.Key7: keys.Key7, window.Key8: keys.Key8, window.Key9: keys.Key9, window.Key0: keys.Key0,
	window.KeyMinus: keys.KeyMinus, window.KeyEqual: keys.KeyEqual, window.KeyBackspace: keys.KeyBackspace, window.KeyTab: keys.KeyTab,
	window.KeyQ: keys.KeyQ, window.KeyW: keys.KeyW, window.KeyE: keys.KeyE, window.KeyR: keys.KeyR, window.KeyT: keys.KeyT,
	window.KeyY: keys.KeyY, window.KeyU: keys.KeyU, window.KeyI: keys.KeyI, window.KeyO: keys.KeyO, window.KeyP: keys.KeyP,
	window.KeyLeftBracket: keys.KeyLeftBracket, window.KeyRightBracket: keys.KeyRightBracket, window.KeyEnter: keys.KeyEnter, window.KeyLeftCtrl: keys.KeyLeftCtrl,
	window.KeyA: keys.KeyA, window.KeyS: keys.KeyS, window.KeyD: keys.KeyD, window.KeyF: keys.KeyF, window.KeyG: keys.KeyG,
	window.KeyH: keys.KeyH, window.KeyJ: keys.KeyJ, window.KeyK: keys.KeyK, window.KeyL: keys.KeyL, window.KeySemicolon: keys.KeySemicolon,
	window.KeyApostrophe: keys.KeyApostrophe, window.KeyGrave: keys.KeyGrave, window.KeyLeftShift: keys.KeyLeftShift, window.KeyBackslash: keys.KeyBackslash,
	window.KeyZ: keys.KeyZ, window.KeyX: keys.KeyX, window.KeyC: keys.KeyC, window.KeyV: keys.KeyV, window.KeyB: keys.KeyB,
	window.KeyN: keys.KeyN, window.KeyM: keys.KeyM, window.KeyComma: keys.KeyComma, window.KeyPeriod: keys.KeyPeriod, window.KeySlash: keys.KeySlash,
	window.KeyRightShift: keys.KeyRightShift, window.KeyKPMultiply: keys.KeyKPMultiply, window.KeyLeftAlt: keys.KeyLeftAlt, window.KeySpace: keys.KeySpace,
	window.KeyCapsLock: keys.KeyCapsLock, window.KeyF1: keys.KeyF1, window.KeyF2: keys.KeyF2, window.KeyF3: keys.KeyF3, window.KeyF4: keys.KeyF4,
	window.KeyF5: keys.KeyF5, window.KeyF6: keys.KeyF6, window.KeyF7: keys.KeyF7, window.KeyF8: keys.KeyF8, window.KeyF9: keys.KeyF9,
	window.KeyF10: keys.KeyF10, window.KeyNumLock: keys.KeyNumLock, window.KeyScrollLock: keys.KeyScrollLock,
	window.KeyKP7: keys.KeyKP7, window.KeyKP8: keys.KeyKP8, window.KeyKP9: keys.KeyKP9, window.KeyKPSubtract: keys.KeyKPSubtract,
	window.KeyKP4: keys.KeyKP4, window.KeyKP5: keys.KeyKP5, window.KeyKP6: keys.KeyKP6, window.KeyKPAdd: keys.KeyKPAdd,
	window.KeyKP1: keys.KeyKP1, window.KeyKP2: keys.KeyKP2, window.KeyKP3: keys.KeyKP3, window.KeyKP0: keys.KeyKP0, window.KeyKPDecimal: keys.KeyKPDecimal,
	window.KeyF11: keys.KeyF11, window.KeyF12: keys.KeyF12, window.KeyKPEnter: keys.KeyKPEnter, window.KeyRightCtrl: keys.KeyRightCtrl,
	window.KeyKPDivide: keys.KeyKPDivide, window.KeyRightAlt: keys.KeyRightAlt, window.KeyHome: keys.KeyHome, window.KeyUp: keys.KeyUp,
	window.KeyPageUp: keys.KeyPageUp, window.KeyLeft: keys.KeyLeft, window.KeyRight: keys.KeyRight, window.KeyEnd: keys.KeyEnd,
	window.KeyDown: keys.KeyDown, window.KeyPageDown: keys.KeyPageDown, window.KeyInsert: keys.KeyInsert, window.KeyDelete: keys.KeyDelete,
	window.KeyKPEqual: keys.KeyKPEqual, window.KeyLeftSuper: keys.KeyLeftSuper, window.KeyRightSuper: keys.KeyRightSuper,
	window.KeyF13: keys.KeyF13, window.KeyF14: keys.KeyF14, window.KeyF15: keys.KeyF15, window.KeyF16: keys.KeyF16,
	window.KeyF17: keys.KeyF17, window.KeyF18: keys.KeyF18, window.KeyF19: keys.KeyF19, window.KeyF20: keys.KeyF20,
	window.KeyF21: keys.KeyF21, window.KeyF22: keys.KeyF22, window.KeyF23: keys.KeyF23, window.KeyF24: keys.KeyF24,
	window.KeyPrintScreen: keys.KeyPrintScreen, window.KeyPause: keys.KeyPause, window.KeyMenu: keys.KeyMenu,
}

// Code returns the key k as package keys has it, or 0 for KeyUnknown. The
// keypad's digits stay digits: see Key.
func Code(k window.Key) keys.Code {
	if int(k) < len(codes) {
		return codes[k]
	}
	return 0
}

// Mods returns the modifiers m as package keys has them. macOS's Command
// key is Super.
func Mods(m window.Mods) keys.Mods {
	return keys.Mods{
		Shift: m.Has(window.ModShift), Ctrl: m.Has(window.ModCtrl), Alt: m.Has(window.ModAlt),
		Super: m.Has(window.ModSuper), Caps: m.Has(window.ModCapsLock), Num: m.Has(window.ModNumLock),
	}
}

// WindowKey returns the key of a window that Code has c for, or KeyUnknown if
// there is none. A key of the keypad that navigates is the one with the digit:
// KeyKP7 for KeyKPHome. For the Home key of the main block ask for c.Main().
func WindowKey(c keys.Code) window.Key { return windowKeys[c] }

var windowKeys = func() map[keys.Code]window.Key {
	m := make(map[keys.Code]window.Key, 2*len(codes))
	for k, c := range codes {
		if c != 0 {
			m[c] = window.Key(k)
			m[c.Nav()] = window.Key(k)
		}
	}
	m[keys.KeyKPSeparator] = window.KeyKPDecimal
	return m
}()

// Key returns the key event e for keys.Encode. text is what it has typed: the
// Text of the TextEvent that follows a press, or "" if none does. That is not
// known until the next event has come. A press with Ctrl or Alt that is a
// shortcut need not wait for it.
//
// A key of the keypad that navigates now (see window.KeyEvent.NavKey) is that
// navigation key, KeyKPHome for the 7 and KeyKPBegin for the 5: see Nav. If
// text came it types after all. The decimal key is KeyKPSeparator if it types a
// comma.
//
// Without Num Lock a key of the keypad that types, as all do on a Mac, is not
// for the application keypad: leave keys.Modes.AppKeypad out for it.
//
// On macOS Option chooses characters, so with the press of a key that types it is
// among the modifiers used up, unless e.Layout says that it made no difference.
// That is so while the window has Option act as Alt
// (window.Window.SetOptionAsAlt).
func Key(e window.KeyEvent, text string) keys.Key {
	k := navigating(e, text)
	k.Text = text
	if k.Code == keys.KeyKPDecimal && text == "," {
		k.Code = keys.KeyKPSeparator
	}
	return k
}

func navigating(e window.KeyEvent, text string) keys.Key {
	if text != "" {
		return key(e)
	}
	probe := e
	if e.Key == window.KeyKP5 { // NavKey has none for it
		probe.Key = window.KeyKP4
	}
	if probe.NavKey() != probe.Key {
		return Nav(e)
	}
	return key(e)
}

// key is Key for a key that does not navigate.
func key(e window.KeyEvent) keys.Key {
	l := e.Layout
	k := keys.Key{
		Code: Code(e.Key), Position: Code(l.Position), Plain: l.Plain, Shifted: l.Shifted, Typed: l.Typed,
		Mods: Mods(e.Mods), Used: Mods(l.Consumed),
		Dead: e.Pressed && l.Plain != 0 && l.Typed == 0,
	}
	switch {
	case !e.Pressed:
		k.Event = keys.Release
	case e.Repeat:
		k.Event = keys.Repeat
	}
	k.Used.Alt = k.Used.Alt || runtime.GOOS == "darwin" && optionChooses(e)
	return k
}

// optionChooses reports whether e is the press of a key on a Mac with an Option held
// that chooses a character: one that is not Alt. With an arrow or Backspace it is Alt.
func optionChooses(e window.KeyEvent) bool {
	return e.Pressed && e.Mods.Has(window.ModAlt) && (e.Layout.Consumed.Has(window.ModAlt) ||
		e.Layout.Typed == 0 && (e.Layout.Plain != 0 || keys.USRune(Code(e.Key)) != 0))
}

// Nav is Key for a key of the keypad that is known to navigate, as one is
// whose press no text followed. If Shift made it navigate while Num Lock is
// on, that Shift is not in the modifiers. For any other key it is Key.
func Nav(e window.KeyEvent) keys.Key {
	k := key(e)
	if nav := k.Code.Nav(); nav != k.Code {
		k = keys.Key{Code: nav, Mods: k.Mods, Event: k.Event}
		k.Mods.Shift = k.Mods.Shift && !k.Mods.Num
	}
	return k
}
