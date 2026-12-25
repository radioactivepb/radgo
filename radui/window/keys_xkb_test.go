//go:build linux

package window

import "testing"

func TestKeyFromKeysym(t *testing.T) {
	for sym, want := range map[uint32]Key{
		'q': KeyQ, 'Q': KeyQ, '5': Key5, '+': KeyEqual, 0xffbe: KeyF1, 0xffd5: KeyF24, 0xff0d: KeyEnter,
		0xffb3: KeyKP3, 0xff9c: KeyKP1, 0xffe1: KeyLeftShift, 0x6c6: KeyUnknown,
	} {
		if got := keyFromKeysym(sym); got != want {
			t.Errorf("keyFromKeysym(%v) = %v, want %v", sym, got, want)
		}
	}
}
