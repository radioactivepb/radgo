package keys

// Code names a key as on a US keyboard. Key says whether it is meant by what
// is printed on it (Key.Code: KeyQ is the key that types "q") or by its place
// (Key.Position: KeyQ is the key right of Tab, also where it types "a"). The
// numbers are this package's own on every system. They are those of Linux's
// evdev, but for the keypad's navigation keys and those evdev has none for.
type Code uint32

const (
	KeyEscape             Code = 1
	Key1                  Code = 2
	Key2                  Code = 3
	Key3                  Code = 4
	Key4                  Code = 5
	Key5                  Code = 6
	Key6                  Code = 7
	Key7                  Code = 8
	Key8                  Code = 9
	Key9                  Code = 10
	Key0                  Code = 11
	KeyMinus              Code = 12
	KeyEqual              Code = 13
	KeyBackspace          Code = 14
	KeyTab                Code = 15
	KeyQ                  Code = 16
	KeyW                  Code = 17
	KeyE                  Code = 18
	KeyR                  Code = 19
	KeyT                  Code = 20
	KeyY                  Code = 21
	KeyU                  Code = 22
	KeyI                  Code = 23
	KeyO                  Code = 24
	KeyP                  Code = 25
	KeyLeftBracket        Code = 26
	KeyRightBracket       Code = 27
	KeyEnter              Code = 28
	KeyLeftCtrl           Code = 29
	KeyA                  Code = 30
	KeyS                  Code = 31
	KeyD                  Code = 32
	KeyF                  Code = 33
	KeyG                  Code = 34
	KeyH                  Code = 35
	KeyJ                  Code = 36
	KeyK                  Code = 37
	KeyL                  Code = 38
	KeySemicolon          Code = 39
	KeyApostrophe         Code = 40
	KeyGrave              Code = 41
	KeyLeftShift          Code = 42
	KeyBackslash          Code = 43
	KeyZ                  Code = 44
	KeyX                  Code = 45
	KeyC                  Code = 46
	KeyV                  Code = 47
	KeyB                  Code = 48
	KeyN                  Code = 49
	KeyM                  Code = 50
	KeyComma              Code = 51
	KeyPeriod             Code = 52
	KeySlash              Code = 53
	KeyRightShift         Code = 54
	KeyKPMultiply         Code = 55
	KeyLeftAlt            Code = 56
	KeySpace              Code = 57
	KeyCapsLock           Code = 58
	KeyF1                 Code = 59
	KeyF2                 Code = 60
	KeyF3                 Code = 61
	KeyF4                 Code = 62
	KeyF5                 Code = 63
	KeyF6                 Code = 64
	KeyF7                 Code = 65
	KeyF8                 Code = 66
	KeyF9                 Code = 67
	KeyF10                Code = 68
	KeyNumLock            Code = 69
	KeyScrollLock         Code = 70
	KeyKP7                Code = 71
	KeyKP8                Code = 72
	KeyKP9                Code = 73
	KeyKPSubtract         Code = 74
	KeyKP4                Code = 75
	KeyKP5                Code = 76
	KeyKP6                Code = 77
	KeyKPAdd              Code = 78
	KeyKP1                Code = 79
	KeyKP2                Code = 80
	KeyKP3                Code = 81
	KeyKP0                Code = 82
	KeyKPDecimal          Code = 83
	KeyF11                Code = 87
	KeyF12                Code = 88
	KeyKPEnter            Code = 96
	KeyRightCtrl          Code = 97
	KeyKPDivide           Code = 98
	KeyPrintScreen        Code = 99
	KeyRightAlt           Code = 100
	KeyHome               Code = 102
	KeyUp                 Code = 103
	KeyPageUp             Code = 104
	KeyLeft               Code = 105
	KeyRight              Code = 106
	KeyEnd                Code = 107
	KeyDown               Code = 108
	KeyPageDown           Code = 109
	KeyInsert             Code = 110
	KeyDelete             Code = 111
	KeyMuteVolume         Code = 113
	KeyLowerVolume        Code = 114
	KeyRaiseVolume        Code = 115
	KeyKPEqual            Code = 117
	KeyPause              Code = 119
	KeyKPSeparator        Code = 121
	KeyLeftSuper          Code = 125
	KeyRightSuper         Code = 126
	KeyMenu               Code = 127
	KeyMediaTrackNext     Code = 163
	KeyMediaPlayPause     Code = 164
	KeyMediaTrackPrevious Code = 165
	KeyMediaStop          Code = 166
	KeyMediaRecord        Code = 167
	KeyMediaRewind        Code = 168
	KeyF13                Code = 183
	KeyF14                Code = 184
	KeyF15                Code = 185
	KeyF16                Code = 186
	KeyF17                Code = 187
	KeyF18                Code = 188
	KeyF19                Code = 189
	KeyF20                Code = 190
	KeyF21                Code = 191
	KeyF22                Code = 192
	KeyF23                Code = 193
	KeyF24                Code = 194
	KeyMediaPause         Code = 201
	KeyMediaPlay          Code = 207
	KeyMediaFastForward   Code = 208
)

// What the keypad's digits and its decimal key are with Num Lock off. They
// are keys of their own here: programs that use the kitty keyboard protocol
// tell them from the other arrows, and the 5 has no other. See Code.Nav.
const (
	KeyKPHome Code = 0x1000 + iota
	KeyKPUp
	KeyKPPageUp
	KeyKPLeft
	KeyKPBegin // the 5
	KeyKPRight
	KeyKPEnd
	KeyKPDown
	KeyKPPageDown
	KeyKPInsert
	KeyKPDelete
)

// Keys that a program can be told of with the kitty keyboard protocol only,
// and that keyboards rarely have. A front end's AltGr is KeyRightAlt, unless
// it wants programs to tell the two apart.
const (
	KeyF25 Code = 0x1100 + iota
	KeyF26
	KeyF27
	KeyF28
	KeyF29
	KeyF30
	KeyF31
	KeyF32
	KeyF33
	KeyF34
	KeyF35
	KeyMediaReverse
	KeyLeftHyper
	KeyRightHyper
	KeyLeftMeta
	KeyRightMeta
	KeyISOLevel3Shift
	KeyISOLevel5Shift
)

// keypadNav has, for each key of the keypad that navigates with Num Lock
// off, its code then and the key of the main block that does the same.
var keypadNav = map[Code]struct{ nav, main Code }{
	KeyKP7: {KeyKPHome, KeyHome}, KeyKP8: {KeyKPUp, KeyUp}, KeyKP9: {KeyKPPageUp, KeyPageUp},
	KeyKP4: {KeyKPLeft, KeyLeft}, KeyKP5: {KeyKPBegin, KeyKPBegin}, KeyKP6: {KeyKPRight, KeyRight},
	KeyKP1: {KeyKPEnd, KeyEnd}, KeyKP2: {KeyKPDown, KeyDown}, KeyKP3: {KeyKPPageDown, KeyPageDown},
	KeyKP0: {KeyKPInsert, KeyInsert}, KeyKPDecimal: {KeyKPDelete, KeyDelete},
}

// keypadMain maps the navigation keys of the keypad to those of the main
// block. The 5 has none there and stays what it is.
var keypadMain = func() map[Code]Code {
	m := make(map[Code]Code, len(keypadNav))
	for _, k := range keypadNav {
		m[k.nav] = k.main
	}
	return m
}()

// Main returns the key of the main block that does the same as a key of the
// keypad that navigates: KeyHome for KeyKPHome, KeyLeft for KeyKPLeft. Any
// other key is returned as it is, also KeyKPBegin, which has none, and keys
// that type. It is for shortcuts, which are to work with either.
//
// Experimental: new in 1.0.
func (c Code) Main() Code {
	if main, ok := keypadMain[c]; ok {
		return main
	}
	return c
}

// Nav returns what a digit or the decimal key of the keypad is with Num
// Lock off: KeyKPHome for KeyKP7, KeyKPBegin for KeyKP5, KeyKPDelete for
// KeyKPDecimal. Any other key is returned as it is.
func (c Code) Nav() Code {
	if k, ok := keypadNav[c]; ok {
		return k.nav
	}
	return c
}
