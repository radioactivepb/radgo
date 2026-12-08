package window

// Key identifies a key by meaning: the letter, digit or function it has
// in the active layout, ignoring modifiers. Shift+1 is still Key1.
type Key uint16

// Key values.
const (
	KeyUnknown Key = iota
	KeyA
	KeyB
	KeyC
	KeyD
	KeyE
	KeyF
	KeyG
	KeyH
	KeyI
	KeyJ
	KeyK
	KeyL
	KeyM
	KeyN
	KeyO
	KeyP
	KeyQ
	KeyR
	KeyS
	KeyT
	KeyU
	KeyV
	KeyW
	KeyX
	KeyY
	KeyZ
	Key0
	Key1
	Key2
	Key3
	Key4
	Key5
	Key6
	Key7
	Key8
	Key9
	KeySpace
	KeyApostrophe
	KeyComma
	KeyMinus
	KeyPeriod
	KeySlash
	KeySemicolon
	KeyEqual
	KeyLeftBracket
	KeyBackslash
	KeyRightBracket
	KeyGrave
	KeyEscape
	KeyEnter
	KeyTab
	KeyBackspace
	KeyInsert
	KeyDelete
	KeyRight
	KeyLeft
	KeyDown
	KeyUp
	KeyPageUp
	KeyPageDown
	KeyHome
	KeyEnd
	KeyCapsLock
	KeyScrollLock
	KeyNumLock
	KeyPrintScreen
	KeyPause
	KeyMenu
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	KeyF13
	KeyF14
	KeyF15
	KeyF16
	KeyF17
	KeyF18
	KeyF19
	KeyF20
	KeyF21
	KeyF22
	KeyF23
	KeyF24
	KeyKP0
	KeyKP1
	KeyKP2
	KeyKP3
	KeyKP4
	KeyKP5
	KeyKP6
	KeyKP7
	KeyKP8
	KeyKP9
	KeyKPDecimal
	KeyKPDivide
	KeyKPMultiply
	KeyKPSubtract
	KeyKPAdd
	KeyKPEnter
	KeyKPEqual
	KeyLeftShift
	KeyLeftCtrl
	KeyLeftAlt
	KeyLeftSuper
	KeyRightShift
	KeyRightCtrl
	KeyRightAlt
	KeyRightSuper
	keyCount
)

var keyNames = [...]string{
	KeyUnknown: "Unknown", KeySpace: "Space", KeyApostrophe: "'", KeyComma: ",", KeyMinus: "-",
	KeyPeriod: ".", KeySlash: "/", KeySemicolon: ";", KeyEqual: "=", KeyLeftBracket: "[",
	KeyBackslash: "\\", KeyRightBracket: "]", KeyGrave: "`", KeyEscape: "Escape", KeyEnter: "Enter",
	KeyTab: "Tab", KeyBackspace: "Backspace", KeyInsert: "Insert", KeyDelete: "Delete",
	KeyRight: "Right", KeyLeft: "Left", KeyDown: "Down", KeyUp: "Up", KeyPageUp: "PageUp",
	KeyPageDown: "PageDown", KeyHome: "Home", KeyEnd: "End", KeyCapsLock: "CapsLock",
	KeyScrollLock: "ScrollLock", KeyNumLock: "NumLock", KeyPrintScreen: "PrintScreen",
	KeyPause: "Pause", KeyMenu: "Menu", KeyKPDecimal: "KP.", KeyKPDivide: "KP/",
	KeyKPMultiply: "KP*", KeyKPSubtract: "KP-", KeyKPAdd: "KP+", KeyKPEnter: "KPEnter",
	KeyKPEqual: "KP=", KeyLeftShift: "LeftShift", KeyLeftCtrl: "LeftCtrl", KeyLeftAlt: "LeftAlt",
	KeyLeftSuper: "LeftSuper", KeyRightShift: "RightShift", KeyRightCtrl: "RightCtrl",
	KeyRightAlt: "RightAlt", KeyRightSuper: "RightSuper",
}

// String returns a short name such as "A", "F5" or "Enter".
func (k Key) String() string {
	switch {
	case k >= KeyA && k <= KeyZ:
		return string(rune('A' + k - KeyA))
	case k >= Key0 && k <= Key9:
		return string(rune('0' + k - Key0))
	case k >= KeyF1 && k <= KeyF24:
		return "F" + itoa(int(k-KeyF1)+1)
	case k >= KeyKP0 && k <= KeyKP9:
		return "KP" + string(rune('0'+k-KeyKP0))
	case int(k) < len(keyNames) && keyNames[k] != "":
		return keyNames[k]
	}
	return "Key(" + itoa(int(k)) + ")"
}

func itoa(v int) string {
	if v < 10 {
		return string(rune('0' + v))
	}
	return itoa(v/10) + string(rune('0'+v%10))
}

// ParseKey returns the Key whose String is name, ignoring case, so
// ParseKey(k.String()) gives k back. It also takes a few common
// spellings: "Esc", "Del", "Ins", "Return", "PgUp", "PgDn", "Plus".
func ParseKey(name string) (Key, bool) {
	if name == "" {
		return KeyUnknown, false
	}
	switch asciiLower(name) {
	case "esc":
		return KeyEscape, true
	case "del":
		return KeyDelete, true
	case "ins":
		return KeyInsert, true
	case "return":
		return KeyEnter, true
	case "pgup":
		return KeyPageUp, true
	case "pgdn":
		return KeyPageDown, true
	case "plus":
		return KeyEqual, true
	}
	l := asciiLower(name)
	for k := KeyUnknown + 1; k < keyCount; k++ {
		if asciiLower(k.String()) == l {
			return k, true
		}
	}
	return KeyUnknown, false
}

// asciiLower is an ASCII-only strings.ToLower, so keys.go needs no imports.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
