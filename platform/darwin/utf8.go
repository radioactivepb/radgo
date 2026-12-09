package darwin

import (
	"strings"
	"unicode/utf8"
)

// utf8Bytes returns the bytes String gives NSString: s itself when it is
// valid UTF-8, otherwise s with each invalid sequence replaced by U+FFFD,
// as Go's own conversions do. It has no build tag so that it is tested on
// every platform.
func utf8Bytes(s string) []byte {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	return []byte(s)
}
