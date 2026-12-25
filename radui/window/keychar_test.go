package window

import "testing"

// The key that types "+" unshifted, as on a German layout, is the one
// "Ctrl++" binds (#496).
func TestPunctKeyPlus(t *testing.T) {
	for c, want := range map[rune]Key{'+': KeyEqual, '=': KeyEqual, '-': KeyMinus, 'ö': KeyUnknown, '#': KeyUnknown} {
		if got := punctKey(c); got != want {
			t.Errorf("punctKey(%q) = %v, want %v", c, got, want)
		}
	}
	sc, err := ParseShortcut("Ctrl++")
	if err != nil {
		t.Fatal(err)
	}
	if !sc.Match(KeyEvent{Key: punctKey('+'), Pressed: true, Mods: ModCtrl}) {
		t.Error("Ctrl++ does not match the + key")
	}
}

// A digit's key that types "+", the Czech 1, keeps its place's name.
func TestCharNamesDigitKeys(t *testing.T) {
	if charNames('+', Key1) {
		t.Error(`the Czech 1 key is named by its "+"`)
	}
	for _, place := range []Key{KeyRightBracket, KeyMinus, KeyEqual, KeyUnknown} {
		if !charNames('+', place) {
			t.Errorf(`a "+" key at %v is not named by its "+"`, place)
		}
	}
	if !charNames('&', Key1) || !charNames('a', Key1) {
		t.Error("another character no longer names the key")
	}
}
