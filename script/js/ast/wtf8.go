package ast

import "unicode/utf8"

// EncodeWTF8 converts UTF-16 code units, which may include lone
// surrogates, to a WTF-8 Go string. Paired surrogates become ordinary
// four-byte UTF-8; lone surrogates become three-byte sequences.
//
// The result is canonical: equal UTF-16 gives equal strings, so they
// can be compared and used as map keys. Joining two WTF-8 strings byte by
// byte is not canonical when the first ends in a lone high surrogate and
// the second starts with a lone low one; join the UTF-16 forms, or
// re-encode, instead.
func EncodeWTF8(u []uint16) string {
	b := make([]byte, 0, len(u))
	for i := 0; i < len(u); i++ {
		c := rune(u[i])
		if c < 0x80 {
			b = append(b, byte(c))
			continue
		}
		if c >= 0xD800 && c < 0xDC00 && i+1 < len(u) && u[i+1] >= 0xDC00 && u[i+1] < 0xE000 {
			c = 0x10000 + (c-0xD800)<<10 + rune(u[i+1]-0xDC00)
			i++
		}
		if c >= 0xD800 && c < 0xE000 {
			b = append(b, 0xE0|byte(c>>12), 0x80|byte(c>>6)&0x3F, 0x80|byte(c)&0x3F)
			continue
		}
		b = utf8.AppendRune(b, c)
	}
	return string(b)
}

// DecodeWTF8 converts a WTF-8 string to UTF-16 code units. Invalid bytes
// decode to U+FFFD. It also accepts a surrogate pair written as two
// three-byte sequences, which EncodeWTF8 never produces.
func DecodeWTF8(s string) []uint16 {
	u := make([]uint16, 0, len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			u = append(u, uint16(c))
			i++
			continue
		}
		// Encoded surrogate: ED A0..BF xx.
		if c == 0xED && i+2 < len(s) && s[i+1] >= 0xA0 && s[i+1] <= 0xBF && s[i+2]&0xC0 == 0x80 {
			u = append(u, uint16(c&0x0F)<<12|uint16(s[i+1]&0x3F)<<6|uint16(s[i+2]&0x3F))
			i += 3
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		if r >= 0x10000 {
			r -= 0x10000
			u = append(u, uint16(0xD800+r>>10), uint16(0xDC00+r&0x3FF))
		} else {
			u = append(u, uint16(r))
		}
	}
	return u
}
