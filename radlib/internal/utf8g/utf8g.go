// Package utf8g decodes UTF-8 from either strings or byte slices without
// converting between them.
package utf8g

import "unicode/utf8"

// Text is a string or byte slice.
type Text interface{ ~string | ~[]byte }

const (
	t1 = 0x00
	tx = 0x80
	t2 = 0xC0
	t3 = 0xE0
	t4 = 0xF0
	t5 = 0xF8
)

// DecodeRune decodes the first rune of s like utf8.DecodeRune: it returns
// (utf8.RuneError, 1) for an invalid byte and (utf8.RuneError, 0) for empty s.
func DecodeRune[T Text](s T) (rune, int) {
	n := len(s)
	if n == 0 {
		return utf8.RuneError, 0
	}
	c0 := s[0]
	if c0 < tx {
		return rune(c0), 1
	}
	switch {
	case c0 < t2:
		return utf8.RuneError, 1
	case c0 < t3:
		if n < 2 || s[1]&0xC0 != tx {
			return utf8.RuneError, 1
		}
		r := rune(c0&0x1F)<<6 | rune(s[1]&0x3F)
		if r < 0x80 {
			return utf8.RuneError, 1
		}
		return r, 2
	case c0 < t4:
		if n < 3 || s[1]&0xC0 != tx || s[2]&0xC0 != tx {
			return utf8.RuneError, 1
		}
		r := rune(c0&0x0F)<<12 | rune(s[1]&0x3F)<<6 | rune(s[2]&0x3F)
		if r < 0x800 || (r >= 0xD800 && r <= 0xDFFF) {
			return utf8.RuneError, 1
		}
		return r, 3
	case c0 < t5:
		if n < 4 || s[1]&0xC0 != tx || s[2]&0xC0 != tx || s[3]&0xC0 != tx {
			return utf8.RuneError, 1
		}
		r := rune(c0&0x07)<<18 | rune(s[1]&0x3F)<<12 | rune(s[2]&0x3F)<<6 | rune(s[3]&0x3F)
		if r < 0x10000 || r > utf8.MaxRune {
			return utf8.RuneError, 1
		}
		return r, 4
	}
	return utf8.RuneError, 1
}

// DecodeLastRune decodes the last rune of s like utf8.DecodeLastRune.
func DecodeLastRune[T Text](s T) (rune, int) {
	end := len(s)
	if end == 0 {
		return utf8.RuneError, 0
	}
	if s[end-1] < tx {
		return rune(s[end-1]), 1
	}
	start := end - 1
	lim := max(end-utf8.UTFMax, 0)
	for start--; start >= lim; start-- {
		if s[start]&0xC0 != tx {
			break
		}
	}
	if start < 0 {
		start = 0
	}
	r, n := DecodeRune(s[start:end])
	if start+n != end {
		return utf8.RuneError, 1
	}
	return r, n
}
