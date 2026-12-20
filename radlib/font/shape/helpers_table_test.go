package shape

import "testing"

func TestIsArabicWordGC(t *testing.T) {
	tests := []struct {
		name string
		gc   uint8
		want bool
	}{
		{"other letter", gcOtherLetter, true},
		{"non-spacing mark", gcNonSpacingMark, true},
		{"decimal number", gcDecimalNumber, true},
		{"currency", gcCurrencySymbol, true},
		{"unassigned", gcUnassigned, true},
		{"private use", gcPrivateUse, true},
		{"space separator", gcSpaceSeparator, false},
		{"lowercase letter", gcLowercaseLetter, false},
		{"format", gcFormat, false},
	}
	for _, tc := range tests {
		if got := isArabicWordGC(tc.gc); got != tc.want {
			t.Errorf("%s: isArabicWordGC = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestIsStch(t *testing.T) {
	tests := []struct {
		a    uint8
		want bool
	}{
		{actSTCHFixed, true}, {actSTCHRepeating, true}, {0, false}, {actSTCHFixed + 100, false},
	}
	for _, tc := range tests {
		if got := isStch(tc.a); got != tc.want {
			t.Errorf("isStch(%d) = %v, want %v", tc.a, got, tc.want)
		}
	}
}

func TestIsMCM(t *testing.T) {
	tests := []struct {
		cp   uint32
		want bool
	}{
		{0x0654, true}, {0x0655, true}, {0x08F3, true}, {0x10EF9, true},
		{0x0651, false}, {0x0041, false}, {0, false},
	}
	for _, tc := range tests {
		if got := isMCM(&glyphInfo{cp: tc.cp}); got != tc.want {
			t.Errorf("isMCM(%#x) = %v, want %v", tc.cp, got, tc.want)
		}
	}
}

func TestRandomNumber(t *testing.T) {
	tests := []struct {
		name  string
		seed  uint32
		first uint32
	}{
		{"seed 1", 1, 48271},
		{"seed 0 stays 0", 0, 0},
		{"32-bit wrap before modulus, as HarfBuzz", 2147483646, 2147387106},
	}
	for _, tc := range tests {
		c := &applyCtx{b: &buffer{}}
		c.b.randomState = tc.seed
		got := c.randomNumber()
		if got != tc.first {
			t.Errorf("%s: first = %d, want %d", tc.name, got, tc.first)
		}
		if got >= 2147483647 {
			t.Errorf("%s: result %d not below modulus", tc.name, got)
		}
	}
}
