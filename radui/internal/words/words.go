// Package words finds words for the widgets and the accessibility tree, so
// that a double click, Ctrl+Right and a screen reader agree on what a word
// is. (For UI Automation on Windows a word also has the spaces after it.)
package words

import (
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// At returns the word segment of s that holds byte i, or the last one when
// i is the end of s. It may be a space or punctuation.
func At(s string, i int) (start, end int) {
	p := strings.LastIndexByte(s[:i], '\n') + 1
	for w := range segment.WordsOptions(s[p:], &Options) {
		if i < p+len(w) || p+len(w) == len(s) {
			return p, p + len(w)
		}
		p += len(w)
	}
	return i, i
}

// Next returns the end of the next word after byte i of s, or len(s).
func Next(s string, i int) int {
	p := i
	if i > 0 && s[i-1] >= utf8.RuneSelf {
		// i may be inside a word that only a dictionary can find, which
		// needs the text before it. After an ASCII byte no such word is
		// cut, and the line need not be read from its start.
		p = strings.LastIndexByte(s[:i], '\n') + 1
	}
	for w := range segment.WordsOptions(s[p:], &Options) {
		p += len(w)
		if p > i && segment.IsWordLike(w) {
			return p
		}
	}
	return len(s)
}

// Prev returns the start of the last word that starts before byte i of s,
// in the line that i is in. Without one it returns the start of the line,
// or, when i is that, the place before the line break.
func Prev(s string, i int) int {
	start := strings.LastIndexByte(s[:i], '\n') + 1
	if i > 0 && start == i {
		return i - 1
	}
	best, p := start, start
	for w := range segment.WordsOptions(s[start:], &Options) {
		if p >= i {
			break
		}
		if segment.IsWordLike(w) {
			best = p
		}
		p += len(w)
	}
	return best
}

// Around returns the word of s that holds byte i or, when there is none,
// the word that ends at i, and else what At returns. Use it when i is the
// caret position nearest to a click, which for the right half of a word's
// last letter is after the word.
func Around(s string, i int) (start, end int) {
	start, end = At(s, i)
	if start < i || segment.IsWordLike(s[start:end]) || i == 0 || s[i-1] == '\n' {
		return start, end
	}
	_, n := utf8.DecodeLastRuneInString(s[:i])
	if a, b := At(s, i-n); segment.IsWordLike(s[a:b]) {
		return a, b
	}
	return start, end
}
