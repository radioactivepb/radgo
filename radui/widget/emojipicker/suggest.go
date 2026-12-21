package emojipicker

import (
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/widget"
)

// maxSuggest is the most rows Suggest offers.
const maxSuggest = 8

// maxShortcode bounds how far back from the caret Suggest looks for the
// colon: longer than any shortcode.
const maxShortcode = 64

// Suggest returns a function for TextField.Suggest that completes the
// ":shortcode" before the caret, once two or more of its letters are
// typed: ":thu" offers 👍 for ":thumbsup:". Each row shows the emoji and
// its shortcode, with the emoji's name in a's locale as detail; picking
// it replaces the colon and the letters with the emoji. It offers at
// most 8 rows. A nil a means English.
//
// The colon must start the text or follow a space or punctuation, so
// "12:30" and "http://" offer nothing.
func Suggest(a *emoji.Annotations) func(text string, caret int) []widget.Suggestion {
	if a == nil {
		a = emoji.English()
	}
	return func(text string, caret int) []widget.Suggestion {
		start, prefix := shortcodeAt(text, caret)
		if start < 0 {
			return nil
		}
		var out []widget.Suggestion
		for code, e := range emoji.ShortcodesWithPrefix(prefix) {
			name := a.Name(e)
			if name == "" {
				name = e.Name()
			}
			out = append(out, widget.Suggestion{
				Text:   e.String() + "  :" + code + ":",
				Detail: name,
				Insert: e.String(),
				Start:  start,
				End:    caret,
			})
			if len(out) == maxSuggest {
				break
			}
		}
		return out
	}
}

// shortcodeAt finds the ":xy" that ends at caret in text: the colon's
// byte offset and the letters after it. It returns -1 when there is
// none, when fewer than two letters follow the colon, or when the
// colon follows a letter or digit.
func shortcodeAt(text string, caret int) (start int, prefix string) {
	if caret < 0 || caret > len(text) {
		return -1, ""
	}
	i := caret
	for i > 0 && caret-i < maxShortcode && isCodeByte(text[i-1]) {
		i--
	}
	if i == 0 || text[i-1] != ':' || caret-i < 2 {
		return -1, ""
	}
	colon := i - 1
	if colon > 0 {
		r, _ := utf8.DecodeLastRuneInString(text[:colon])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ':' || r == '/' {
			return -1, "" // inside a word, a time, a URL, or "::"
		}
	}
	return colon, text[i:caret]
}

// isCodeByte reports whether b can be part of a shortcode: lower-case
// ASCII letters, digits, '_', '-' and '+'.
func isCodeByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '+'
}
