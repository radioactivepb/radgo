package utf8g

import (
	"testing"
	"unicode/utf8"
)

func TestDecodeCases(t *testing.T) {
	for _, c := range []struct {
		name  string
		in    string
		r     rune
		n     int
		lastR rune
		lastN int
	}{
		{"empty", "", utf8.RuneError, 0, utf8.RuneError, 0},
		{"ascii", "a", 'a', 1, 'a', 1},
		{"nul", "\x00", 0, 1, 0, 1},
		{"two bytes", "é", 'é', 2, 'é', 2},
		{"three bytes", "€", '€', 3, '€', 3},
		{"four bytes", "😀", '😀', 4, '😀', 4},
		{"max rune", "\U0010ffff", 0x10ffff, 4, 0x10ffff, 4},
		{"lone continuation", "\x80", utf8.RuneError, 1, utf8.RuneError, 1},
		{"c0 overlong lead", "\xc0\x80", utf8.RuneError, 1, utf8.RuneError, 1},
		{"c1 overlong lead", "\xc1\xbf", utf8.RuneError, 1, utf8.RuneError, 1},
		{"overlong two byte", "\xc0\xaf", utf8.RuneError, 1, utf8.RuneError, 1},
		{"truncated two byte", "\xc3", utf8.RuneError, 1, utf8.RuneError, 1},
		{"bad two byte tail", "\xc3a", utf8.RuneError, 1, 'a', 1},
		{"overlong three byte", "\xe0\x80\xaf", utf8.RuneError, 1, utf8.RuneError, 1},
		{"surrogate", "\xed\xa0\x80", utf8.RuneError, 1, utf8.RuneError, 1},
		{"truncated three byte", "\xe2\x82", utf8.RuneError, 1, utf8.RuneError, 1},
		{"bad three byte tail", "\xe2\x82a", utf8.RuneError, 1, 'a', 1},
		{"overlong four byte", "\xf0\x80\x80\xaf", utf8.RuneError, 1, utf8.RuneError, 1},
		{"above max rune", "\xf4\x90\x80\x80", utf8.RuneError, 1, utf8.RuneError, 1},
		{"truncated four byte", "\xf0\x9f\x98", utf8.RuneError, 1, utf8.RuneError, 1},
		{"bad four byte tail", "\xf0\x9f\x98a", utf8.RuneError, 1, 'a', 1},
		{"five byte lead", "\xf8\x88\x80\x80\x80", utf8.RuneError, 1, utf8.RuneError, 1},
		{"ff", "\xff", utf8.RuneError, 1, utf8.RuneError, 1},
		{"valid then rest", "é!", 'é', 2, '!', 1},
		{"encoded replacement char", "\xef\xbf\xbd", utf8.RuneError, 3, utf8.RuneError, 3},
	} {
		wr, wn := utf8.DecodeRuneInString(c.in)
		if wr != c.r || wn != c.n {
			t.Fatalf("%s: table disagrees with the standard library: %U/%d vs %U/%d", c.name, c.r, c.n, wr, wn)
		}
		if r, n := DecodeRune(c.in); r != c.r || n != c.n {
			t.Errorf("%s: DecodeRune(string) = %U/%d, want %U/%d", c.name, r, n, c.r, c.n)
		}
		if r, n := DecodeRune([]byte(c.in)); r != c.r || n != c.n {
			t.Errorf("%s: DecodeRune([]byte) = %U/%d, want %U/%d", c.name, r, n, c.r, c.n)
		}
		if r, n := DecodeLastRune(c.in); r != c.lastR || n != c.lastN {
			t.Errorf("%s: DecodeLastRune = %U/%d, want %U/%d", c.name, r, n, c.lastR, c.lastN)
		}
	}
}

type named string

func TestDecodeNamedTypes(t *testing.T) {
	if r, n := DecodeRune(named("€x")); r != '€' || n != 3 {
		t.Errorf("named string: %U/%d", r, n)
	}
	type bs []byte
	if r, n := DecodeLastRune(bs("a€")); r != '€' || n != 3 {
		t.Errorf("named slice: %U/%d", r, n)
	}
}

// TestDecodeExhaustive compares with the standard library on every
// sequence of up to 3 bytes drawn from bytes that matter at each position,
// and on every scalar value.
func TestDecodeExhaustive(t *testing.T) {
	pool := []byte{0x00, 0x41, 0x7f, 0x80, 0x8f, 0x90, 0x9f, 0xa0, 0xbf, 0xc0, 0xc1, 0xc2, 0xdf, 0xe0, 0xe1, 0xec, 0xed, 0xee, 0xef, 0xf0, 0xf1, 0xf4, 0xf5, 0xf8, 0xff}
	check := func(b []byte) {
		r1, n1 := utf8.DecodeRune(b)
		r2, n2 := DecodeRune(b)
		l1, m1 := utf8.DecodeLastRune(b)
		l2, m2 := DecodeLastRune(b)
		if r1 != r2 || n1 != n2 || l1 != l2 || m1 != m2 {
			t.Fatalf("%x: std %U/%d %U/%d, got %U/%d %U/%d", b, r1, n1, l1, m1, r2, n2, l2, m2)
		}
	}
	for _, a := range pool {
		check([]byte{a})
		for _, b := range pool {
			check([]byte{a, b})
			for _, c := range pool {
				check([]byte{a, b, c})
				for _, d := range pool {
					check([]byte{a, b, c, d})
				}
			}
		}
	}
	var buf [4]byte
	for r := rune(0); r <= utf8.MaxRune; r++ {
		n := utf8.EncodeRune(buf[:], r)
		check(buf[:n])
	}
}
