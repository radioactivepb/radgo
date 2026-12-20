package darwin

import (
	"strings"
	"unicode/utf8"
)

// utf8Bytes returns the bytes String gives NSString: s itself when it is
// valid UTF-8, otherwise s with each run of invalid bytes replaced by one
// U+FFFD (strings.ToValidUTF8; a []rune conversion would give one U+FFFD per
// byte instead). It has no build tag so that it is tested on every platform.
func utf8Bytes(s string) []byte {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return []byte(s)
}
