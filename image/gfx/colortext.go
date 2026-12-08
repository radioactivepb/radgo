package gfx

import (
	"errors"
	"fmt"
)

// ErrColorSyntax is returned, wrapped, by [ParseColor] and
// [Color.UnmarshalText] for text that is not a hex colour.
var ErrColorSyntax = errors.New("gfx: invalid colour")

// ParseColor parses a CSS hex colour: "#rgb", "#rgba", "#rrggbb" or
// "#rrggbbaa", in either letter case. The short forms repeat each digit,
// so "#f80" is "#ff8800". A colour without an alpha digit is opaque.
func ParseColor(s string) (Color, error) {
	var c Color
	if err := c.UnmarshalText([]byte(s)); err != nil {
		return Color{}, err
	}
	return c, nil
}

// String returns c as CSS hex text, the form [Color.MarshalText] writes.
func (c Color) String() string { return string(c.AppendText(nil)) }

// AppendText appends c as lower-case CSS hex text to b: "#rrggbb" when c
// is opaque, "#rrggbbaa" otherwise.
func (c Color) AppendText(b []byte) []byte {
	const hex = "0123456789abcdef"
	b = append(b, '#')
	for _, v := range [4]uint8{c.R, c.G, c.B, c.A} {
		b = append(b, hex[v>>4], hex[v&15])
	}
	if c.A == 255 {
		b = b[:len(b)-2]
	}
	return b
}

// MarshalText implements encoding.TextMarshaler, so a Color is written as
// "#rrggbb" or "#rrggbbaa" in JSON, TOML, YAML and other text formats.
// It never fails.
func (c Color) MarshalText() ([]byte, error) { return c.AppendText(nil), nil }

// UnmarshalText implements encoding.TextUnmarshaler, accepting what
// [ParseColor] accepts. On error c is left unchanged.
func (c *Color) UnmarshalText(text []byte) error {
	n := len(text)
	if n < 1 || text[0] != '#' || (n != 4 && n != 5 && n != 7 && n != 9) {
		return fmt.Errorf("%w %q: want #rgb, #rgba, #rrggbb or #rrggbbaa", ErrColorSyntax, text)
	}
	var v [4]uint8
	v[3] = 255
	digits := text[1:]
	short := n <= 5
	count := len(digits)
	if !short {
		count /= 2
	}
	for i := range count {
		var hi, lo byte
		if short {
			hi, lo = digits[i], digits[i]
		} else {
			hi, lo = digits[2*i], digits[2*i+1]
		}
		h, ok1 := unhex(hi)
		l, ok2 := unhex(lo)
		if !ok1 || !ok2 {
			return fmt.Errorf("%w %q: not a hex digit", ErrColorSyntax, text)
		}
		v[i] = h<<4 | l
	}
	*c = Color{v[0], v[1], v[2], v[3]}
	return nil
}

func unhex(b byte) (uint8, bool) {
	switch {
	case '0' <= b && b <= '9':
		return b - '0', true
	case 'a' <= b && b <= 'f':
		return b - 'a' + 10, true
	case 'A' <= b && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}
