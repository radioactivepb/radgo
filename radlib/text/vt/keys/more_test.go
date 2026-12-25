package keys

import "testing"

func TestIsModifier(t *testing.T) {
	for _, k := range []Code{KeyLeftCtrl, KeyRightCtrl, KeyLeftShift, KeyRightShift, KeyLeftAlt, KeyRightAlt, KeyLeftSuper, KeyRightSuper, KeyCapsLock} {
		if !IsModifier(k) {
			t.Errorf("%d is a modifier", k)
		}
	}
	for _, k := range []Code{KeyA, KeyEnter, KeyEscape, KeyF1} {
		if IsModifier(k) {
			t.Errorf("%d is not a modifier", k)
		}
	}
}

func TestCtrlBytes(t *testing.T) {
	for c, want := range map[byte]byte{
		'a': 1, 'z': 26, ' ': 0, '2': 0, '@': 0, '[': 0x1b, '3': 0x1b, '\\': 0x1c, '4': 0x1c,
		']': 0x1d, '5': 0x1d, '6': 0x1e, '/': 0x1f, '-': 0x1f, '7': 0x1f, '8': 0x7f,
	} {
		if got, ok := ctrlByte(c); !ok || got != want {
			t.Errorf("ctrlByte(%q) = %#x, %v; want %#x", c, got, ok, want)
		}
	}
	for _, c := range []byte{'1', '9', '0', '.', ';'} {
		if _, ok := ctrlByte(c); ok {
			t.Errorf("ctrlByte(%q) has a control code", c)
		}
	}
}

func TestKeyForRune(t *testing.T) {
	for r, want := range map[rune]Code{'a': 30, 'A': 30, '1': 2, '!': 2, '/': 53, ' ': KeySpace, '*': 9, 'é': 0} {
		if got := KeyForRune(r); got != want {
			t.Errorf("KeyForRune(%q) = %d, want %d", r, got, want)
		}
	}
	for _, c := range []struct {
		r       rune
		key     Code
		shifted bool
	}{
		{'a', 30, false}, {'A', 30, true}, {'!', 2, true}, {'1', 2, false}, {'+', 13, true}, {' ', KeySpace, false}, {'é', 0, false},
	} {
		if k, s := KeyForRuneShifted(c.r); k != c.key || s != c.shifted {
			t.Errorf("KeyForRuneShifted(%q) = %d, %v; want %d, %v", c.r, k, s, c.key, c.shifted)
		}
	}
}

func TestItoa(t *testing.T) {
	for n, want := range map[int]string{0: "0", 7: "7", 42: "42", 1234567: "1234567"} {
		if got := itoa(n); got != want {
			t.Errorf("itoa(%d) = %q", n, got)
		}
	}
}

func TestEncodeRuneMore(t *testing.T) {
	for _, c := range []struct {
		r         rune
		ctrl, alt bool
		want      string
	}{
		{'[', true, false, "\x1b"},
		{'1', true, false, ""},
		{'a', true, true, "\x1b\x01"},
		{'€', false, false, "€"},
	} {
		if got := string(encodeRune(c.r, Mods{Ctrl: c.ctrl, Alt: c.alt})); got != c.want {
			t.Errorf("encodeRune(%q, %v, %v) = %q, want %q", c.r, c.ctrl, c.alt, got, c.want)
		}
	}
}

func TestEncodeMouseFormats(t *testing.T) {
	tests := []struct {
		f    MouseFormat
		m    Mouse
		want string
	}{
		{FormatURXVT, Mouse{Button: MouseLeft, X: 4, Y: 2}, "\x1b[32;5;3M"},
		{FormatURXVT, Mouse{Button: MouseLeft, X: 4, Y: 2, Release: true}, "\x1b[35;5;3M"},
		{FormatURXVT, Mouse{Button: MouseWheelUp, X: 4, Y: 2, Release: true}, ""},
		{FormatUTF8, Mouse{Button: MouseLeft, X: 300, Y: 2}, "\x1b[M ō#"},
		{FormatUTF8, Mouse{Button: MouseLeft, X: 2100, Y: 2}, ""},
		{FormatSGRPixels, Mouse{Button: MouseRight, PixelX: 120, PixelY: 33}, "\x1b[<2;121;34M"},
		{FormatSGRPixels, Mouse{Button: MouseRight, PixelX: 120, PixelY: 33, Release: true}, "\x1b[<2;121;34m"},
		{FormatX10, Mouse{Button: MouseWheelLeft}, "\x1b[Mb!!"},
	}
	for _, tt := range tests {
		if got := string(EncodeMouse(tt.m, tt.f)); got != tt.want {
			t.Errorf("%d %+v: %q, want %q", tt.f, tt.m, got, tt.want)
		}
	}
}
