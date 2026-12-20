package win32

import (
	"errors"
	"strings"
	"unicode/utf16"
)

// errNUL is returned for a string argument that holds a NUL, which the
// UTF-16 copy would end at: a path such as "a.exe\x00.txt" would reach
// Windows as "a.exe".
var errNUL = errors.New("win32: string argument contains NUL")

// utf16z returns s as NUL-terminated UTF-16, refusing a NUL inside s.
func utf16z(s string) ([]uint16, error) {
	if strings.IndexByte(s, 0) >= 0 {
		return nil, errNUL
	}
	return append(utf16.Encode([]rune(s)), 0), nil
}
