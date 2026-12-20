package text

import "git.radon.win/radon/radgo/radlib/unicode/segment"

// firstGrapheme returns the length of the grapheme cluster at the start
// of s. Between two ASCII characters there is always a boundary except
// inside CR LF, so most UI text skips the full segmentation rules.
func firstGrapheme(s string) int {
	if len(s) == 0 {
		return 0
	}
	if c := s[0]; c < 0x80 {
		if len(s) == 1 {
			return 1
		}
		if n := s[1]; n < 0x80 {
			if c == '\r' && n == '\n' {
				return 2
			}
			return 1
		}
	}
	return segment.FirstGrapheme(s)
}

// graphemes iterates over the grapheme clusters of s.
func graphemes(s string) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for len(s) > 0 {
			n := firstGrapheme(s)
			if !yield(s[:n]) {
				return
			}
			s = s[n:]
		}
	}
}
