package ast

import (
	"slices"
	"testing"
	"unicode/utf16"
)

func TestWTF8RoundTrip(t *testing.T) {
	cases := [][]uint16{
		nil,
		utf16.Encode([]rune("abc")),
		utf16.Encode([]rune("héllo 😀 世界")),
		{0xD800},
		{0xDC00, 'a'},
		{'x', 0xD83D, 0xDE00, 0xD83D},
		{0xDBFF, 0xDBFF, 0xDFFF},
	}
	for _, u := range cases {
		s := EncodeWTF8(u)
		if got := DecodeWTF8(s); !slices.Equal(got, u) && !(len(got) == 0 && len(u) == 0) {
			t.Errorf("%x: round trip gave %x", u, got)
		}
	}
	if s := EncodeWTF8(utf16.Encode([]rune("😀"))); s != "😀" {
		t.Errorf("paired surrogates should be plain UTF-8, got %q", s)
	}
}
