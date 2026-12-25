package terminal

import (
	"runtime"

	"git.radon.win/radon/radgo/radlib/text/vt/keys"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/terminal/keymap"
	"git.radon.win/radon/radgo/radui/window"
)

// heldKey is a press that waits for its text, which comes as a TextEvent of
// its own right after it, or not at all: what the layout types decides what is
// sent.
type heldKey struct {
	key keys.Key
	// nav is the keypad key as a navigation key: the one it is if no text
	// comes. Some layouts type even without Num Lock (Shift alone in the
	// French ones, always with the option numpad:mac). Its Code is 0 for other
	// keys.
	nav   keys.Key
	modes keys.Modes // at the press
	from  window.Key
	// altGr says that Ctrl and Alt are held on Windows, which reports AltGr
	// like that, and the layout is not known: if text comes it was AltGr.
	altGr bool
}

// encode returns what the key sends once text has come, or "" for none, and the
// key that it was.
func (h *heldKey) encode(text string) ([]byte, keys.Code) {
	k, m := h.key, h.modes
	switch {
	case text == "" && h.nav.Code != 0:
		k = h.nav
	case text != "" && h.nav.Code != 0:
		m.AppKeypad = false // it types
	case text != "" && h.altGr:
		k.Used.Ctrl, k.Used.Alt = true, true
	}
	if k.Code == keys.KeyKPDecimal && text == "," {
		k.Code = keys.KeyKPSeparator
	}
	k.Text = text
	return keys.Encode(k, m), k.Code
}

// windowEvent returns e as it came from the window.
func windowEvent(e *widget.KeyEvent) window.KeyEvent {
	return window.KeyEvent{Key: e.Key, Code: e.Code, Pressed: e.Pressed, Repeat: e.Repeat, Mods: e.Mods, Layout: e.Layout}
}

// sends reports whether e is a key for the program. The app may have a use for
// those three.
func sends(e *widget.KeyEvent) bool {
	switch e.Key {
	case window.KeyMenu, window.KeyPrintScreen, window.KeyPause:
		return isChar(e)
	}
	return keymap.Code(e.Key) != 0 || isChar(e)
}

// typedKey returns e with a key of the keypad as the character it types, also
// where it navigates.
func typedKey(e *widget.KeyEvent) keys.Key {
	k := keymap.Key(windowEvent(e), "")
	if navigates(e.Key) {
		k.Code, k.Mods = keymap.Code(e.Key), keymap.Mods(e.Mods)
	}
	// As in keymap.Key, but by isMac, which the tests set.
	k.Used.Alt = e.Layout.Consumed.Has(window.ModAlt) ||
		isMac && e.Pressed && k.Mods.Alt && e.Layout.Typed == 0 && (e.Layout.Plain != 0 || typesText(k.Code))
	return k
}

// hold returns the press e, in modes m, if it has to wait for text, or nil if
// it can be sent at once.
func hold(e *widget.KeyEvent, k keys.Key, m keys.Modes) *heldKey {
	if !isChar(e) && !typesText(k.Code) {
		return nil
	}
	h := &heldKey{key: k, modes: m, from: e.Key}
	// A Mac's keypad has no Num Lock and always types.
	if navigates(e.Key) && !isMac && (!k.Mods.Num || k.Mods.Shift) {
		h.nav = keymap.Nav(windowEvent(e))
		return h
	}
	if m.KittyFlags != 0 && k.Mods.Super && !k.Used.Super {
		return nil // a shortcut there, whatever it types
	}
	h.altGr = runtime.GOOS == "windows" && !isMac && !isChar(e) && k.Mods.Ctrl && k.Mods.Alt
	if h.altGr || !(k.Mods.Ctrl && !k.Used.Ctrl) && !(k.Mods.Alt && !k.Used.Alt) {
		return h
	}
	return nil
}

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
	return !(e.Key >= window.KeyKP0 && e.Key <= window.KeyKPEqual) && (e.Layout.Plain != 0 || e.Layout.Typed != 0)
}
