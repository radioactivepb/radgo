// Package punycode implements Punycode (RFC 3492), the encoding used for
// internationalized domain name labels.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package punycode

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	base        = 36
	tMin        = 1
	tMax        = 26
	skew        = 38
	damp        = 700
	initialBias = 72
	initialN    = 128
)

// ErrInvalid is returned for input that is not valid Punycode.
var ErrInvalid = errors.New("punycode: invalid input")

// ErrOverflow is returned when decoding or encoding would overflow.
var ErrOverflow = errors.New("punycode: overflow")

func adapt(delta, numPoints int, first bool) int {
	if first {
		delta /= damp
	} else {
		delta /= 2
	}
	delta += delta / numPoints
	k := 0
	for delta > ((base-tMin)*tMax)/2 {
		delta /= base - tMin
		k += base
	}
	return k + (base-tMin+1)*delta/(delta+skew)
}

func digit(d int) byte {
	if d < 26 {
		return byte('a' + d)
	}
	return byte('0' + d - 26)
}

const maxInt = 1<<31 - 1

// Encode returns the Punycode encoding of s (without any "xn--" prefix).
func Encode(s string) (string, error) {
	rs := []rune(s)
	var out strings.Builder
	for _, r := range rs {
		if r < 0x80 {
			out.WriteByte(byte(r))
		}
	}
	b := out.Len()
	h := b
	if b > 0 {
		out.WriteByte('-')
	}
	n, delta, bias := initialN, 0, initialBias
	for h < len(rs) {
		m := maxInt
		for _, r := range rs {
			if int(r) >= n && int(r) < m {
				m = int(r)
			}
		}
		if m-n > (maxInt-delta)/(h+1) {
			return "", ErrOverflow
		}
		delta += (m - n) * (h + 1)
		n = m
		for _, r := range rs {
			c := int(r)
			if c < n {
				delta++
				if delta == 0 || delta > maxInt {
					return "", ErrOverflow
				}
			}
			if c == n {
				q := delta
				for k := base; ; k += base {
					t := k - bias
					if t < tMin {
						t = tMin
					} else if t > tMax {
						t = tMax
					}
					if q < t {
						break
					}
					out.WriteByte(digit(t + (q-t)%(base-t)))
					q = (q - t) / (base - t)
				}
				out.WriteByte(digit(q))
				bias = adapt(delta, h+1, h == b)
				delta = 0
				h++
			}
		}
		delta++
		n++
	}
	return out.String(), nil
}

// Decode decodes a Punycode string (without any "xn--" prefix).
func Decode(s string) (string, error) {
	var out []rune
	b := strings.LastIndexByte(s, '-')
	if b < 0 {
		b = 0
	} else {
		for i := 0; i < b; i++ {
			if s[i] >= 0x80 {
				return "", ErrInvalid
			}
			out = append(out, rune(s[i]))
		}
		b++
	}
	n, i, bias := initialN, 0, initialBias
	for in := b; in < len(s); {
		oldi, w := i, 1
		for k := base; ; k += base {
			if in >= len(s) {
				return "", ErrInvalid
			}
			c := s[in]
			in++
			var d int
			switch {
			case c >= '0' && c <= '9':
				d = int(c-'0') + 26
			case c >= 'A' && c <= 'Z':
				d = int(c - 'A')
			case c >= 'a' && c <= 'z':
				d = int(c - 'a')
			default:
				return "", ErrInvalid
			}
			if d > (maxInt-i)/w {
				return "", ErrOverflow
			}
			i += d * w
			t := k - bias
			if t < tMin {
				t = tMin
			} else if t > tMax {
				t = tMax
			}
			if d < t {
				break
			}
			if w > maxInt/(base-t) {
				return "", ErrOverflow
			}
			w *= base - t
		}
		l := len(out) + 1
		bias = adapt(i-oldi, l, oldi == 0)
		if i/l > maxInt-n {
			return "", ErrOverflow
		}
		n += i / l
		i %= l
		if n > utf8.MaxRune || (n >= 0xD800 && n <= 0xDFFF) {
			return "", ErrInvalid
		}
		out = append(out, 0)
		copy(out[i+1:], out[i:])
		out[i] = rune(n)
		i++
	}
	return string(out), nil
}
