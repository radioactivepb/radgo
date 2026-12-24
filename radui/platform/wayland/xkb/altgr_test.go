package xkb

import "testing"

// TestToUpperGeorgian: Caps Lock leaves Georgian letters alone (#415).
func TestToUpperGeorgian(t *testing.T) {
	if got := ToUpper(0x010010e5); got != 0x010010e5 {
		t.Errorf("ToUpper(U+10E5) = %#x", got)
	}
}
