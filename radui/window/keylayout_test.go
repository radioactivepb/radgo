package window

import "testing"

// TestScanPosition checks the Windows scan codes that differ from evdev's.
func TestScanPosition(t *testing.T) {
	for code, want := range map[uint32]Key{
		0x01: KeyEscape, 0x1A: KeyLeftBracket, 0x2B: KeyBackslash, 0x47: KeyKP7, 0x147: KeyHome, 0x1C: KeyEnter,
		0x11C: KeyKPEnter, 0x45: KeyPause, 0x145: KeyNumLock, 0x35: KeySlash, 0x135: KeyKPDivide, 0x57: KeyF11,
		0x59: KeyKPEqual, 0x15B: KeyLeftSuper, 0x138: KeyRightAlt, 0x56: KeyUnknown, 0x120: KeyUnknown, 0x1FF: KeyUnknown,
	} {
		if got := scanPosition(code); got != want {
			t.Errorf("scan code %#x: %v, want %v", code, got, want)
		}
	}
}
