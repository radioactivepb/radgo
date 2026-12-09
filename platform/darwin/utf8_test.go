package darwin

import (
	"testing"
	"unicode/utf8"
)

func TestUTF8Bytes(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"plain", "plain"},
		{"café 日本 \U0001F600", "café 日本 \U0001F600"},
		{"a\x00b", "a\x00b"}, // NUL is valid UTF-8 and kept
		{"a\xffb", "a�b"},
		{"a\xffb\xc3", "a�b�"},
		{"\xed\xa0\x80", "�"},     // UTF-16 surrogate
		{"\xc0\xaf", "�"},         // overlong
		{"\xf4\x90\x80\x80", "�"}, // above U+10FFFF
	} {
		got := utf8Bytes(c.in)
		if string(got) != c.want || !utf8.Valid(got) {
			t.Errorf("utf8Bytes(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
