package spell

import (
	"slices"
	"testing"
)

func TestReverseBytes(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""}, {"a", "a"}, {"abc", "cba"}, {"ab\xdf", "\xdfba"},
	}
	for _, tc := range tests {
		if got := reverseBytes(tc.in); got != tc.want {
			t.Errorf("reverseBytes(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCharsetReverse(t *testing.T) {
	tests := []struct {
		name string
		utf8 bool
		in   string
		want string
	}{
		{"utf8 ascii", true, "abc", "cba"},
		{"utf8 multibyte", true, "aß€", "€ßa"},
		{"utf8 empty", true, "", ""},
		{"8-bit is bytewise", false, "ab\xdf", "\xdfba"},
	}
	for _, tc := range tests {
		cs := &charset{utf8: tc.utf8}
		if got := cs.reverse(tc.in); got != tc.want {
			t.Errorf("%s: reverse(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestReverseCondition(t *testing.T) {
	// The input is a condition whose bytes were already reversed.
	tests := []struct{ name, in, want string }{
		{"literal", "cba", "cba"},
		{"class", "x]cba[", "x[cba]"},
		{"negated class", "x]uoiea^[", "x[^uoiea]"},
		{"empty", "", ""},
	}
	for _, tc := range tests {
		if got := reverseCondition(tc.in); got != tc.want {
			t.Errorf("%s: reverseCondition(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestDictionaryCharsOf(t *testing.T) {
	tests := []struct {
		name string
		d    *Dictionary
		in   string
		want []rune
	}{
		{"no charset", &Dictionary{}, "aß", []rune{'a', 'ß'}},
		{"utf8 charset", &Dictionary{cs: &charset{utf8: true}}, "aß", []rune{'a', 'ß'}},
	}
	for _, tc := range tests {
		if got := tc.d.charsOf(tc.in); !slices.Equal(got, tc.want) {
			t.Errorf("%s: charsOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSharpS(t *testing.T) {
	tests := []struct {
		utf8 bool
		want string
	}{{true, "\xc3\x9f"}, {false, "\xdf"}}
	for _, tc := range tests {
		d := &Dictionary{}
		d.utf8 = tc.utf8
		if got := d.sharpS(); got != tc.want {
			t.Errorf("utf8=%v: sharpS = %q, want %q", tc.utf8, got, tc.want)
		}
	}
}

func TestByteAt(t *testing.T) {
	tests := []struct {
		s    string
		i    int
		want byte
	}{{"abc", 0, 'a'}, {"abc", 2, 'c'}, {"abc", 3, 0}, {"", 0, 0}}
	for _, tc := range tests {
		if got := byteAt(tc.s, tc.i); got != tc.want {
			t.Errorf("byteAt(%q,%d) = %d, want %d", tc.s, tc.i, got, tc.want)
		}
	}
}
