package emojipicker

import (
	"cmp"
	"slices"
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
// it replaces the colon and the letters with the emoji. A shortcode that
// is just the letters typed comes first, then the rest as their emoji
// stand in the picker (emoji.Emoji.Index), and in byte order of the
// shortcode for one emoji. It offers at most 8 rows. A nil a means
// English.
//
// The colon must not follow a letter or number, a colon or a slash, so
// "12:30", "NOTE:sm" and "http://" offer nothing. Chinese and Japanese
// characters are the exception, as those scripts put no spaces between
// words: "日本語:sm" offers completions.
func Suggest(a *emoji.Annotations) func(text string, caret int) []widget.Suggestion {
	if a == nil {
		a = emoji.English()
	}
	return func(text string, caret int) []widget.Suggestion {
		start, prefix := shortcodeAt(text, caret)
		if start < 0 {
			return nil
		}
		type match struct {
			code string
			e    *emoji.Emoji
		}
		var found []match
		for code, e := range emoji.ShortcodesWithPrefix(prefix) {
			found = append(found, match{code, e})
		}
		// The sort is stable, so shortcodes of one emoji stay in byte
		// order. Byte order alone would put thumbs down before thumbs up.
		slices.SortStableFunc(found, func(x, y match) int {
			switch {
			case x.code == prefix:
				return -1
			case y.code == prefix:
				return 1
			}
			return cmp.Compare(x.e.Index(), y.e.Index())
		})
		var out []widget.Suggestion
		for _, m := range found[:min(len(found), maxSuggest)] {
			code, e := m.code, m.e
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
		}
		return out
	}
}

// shortcodeAt finds the ":xy" that ends at caret in text: the colon's
// byte offset and the letters after it. It returns -1 when there is
// none, when fewer than two letters follow the colon, or when the
// colon is inside a word (inWord).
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
		if inWord(text[:colon]) {
			return -1, "" // inside a word, a time, a URL, or "::"
		}
	}
	return colon, text[i:caret]
}

// inWord reports whether a colon after s would be inside a word: s
// ends in a letter or number (after any combining marks), a colon or a
// slash. Chinese and Japanese characters do not count, as those scripts
// put no spaces between words.
func inWord(s string) bool {
	for s != "" {
		r, n := utf8.DecodeLastRuneInString(s)
		if unicode.IsMark(r) {
			s = s[:len(s)-n]
			continue
		}
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) ||
			r >= 0x3000 && r <= 0x30FF || r >= 0xFF60 && r <= 0xFF9F {
			return false // also the kana marks of the Common script: ー ﾞ ﾟ
		}
		return unicode.IsLetter(r) || unicode.IsNumber(r) || r == ':' || r == '/'
	}
	return false
}

// isCodeByte reports whether b can be part of a shortcode: lower-case
// ASCII letters, digits, '_', '-' and '+'.
func isCodeByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '+'
}
