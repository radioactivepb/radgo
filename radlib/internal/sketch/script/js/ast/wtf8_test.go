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

// FuzzWTF8 checks that UTF-16 round-trips through WTF-8, that
// EncodeWTF8 output is canonical (never a surrogate pair written as two
// three-byte sequences) and that DecodeWTF8 accepts any bytes.
func FuzzWTF8(f *testing.F) {
	f.Add([]byte{0x00, 0xD8, 0x00, 0xDC}, "\xed\xa0\x80\xed\xb0\x80")
	f.Add([]byte{0x3D, 0xD8, 'a', 0}, "\xed\xa0")
	f.Fuzz(func(t *testing.T, b []byte, s string) {
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		w := EncodeWTF8(u)
		if got := DecodeWTF8(w); !slices.Equal(got, u) {
			t.Fatalf("%x: round trip gave %x", u, got)
		}
		for i := 0; i+5 < len(w); i++ {
			if w[i] == 0xED && w[i+1] >= 0xA0 && w[i+1] <= 0xAF && w[i+3] == 0xED && w[i+4] >= 0xB0 && w[i+4] <= 0xBF {
				t.Fatalf("%x: encoded pair %q is not canonical", u, w)
			}
		}
		d := DecodeWTF8(s)
		if len(d) > len(s) {
			t.Fatalf("%q decoded to %d units", s, len(d))
		}
		if got := DecodeWTF8(EncodeWTF8(d)); !slices.Equal(got, d) {
			t.Fatalf("%q: re-encoding changed %x to %x", s, d, got)
		}
	})
}
