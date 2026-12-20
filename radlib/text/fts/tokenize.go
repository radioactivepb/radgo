package fts

import (
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

// A Token is one indexed term and where it came from in the text.
type Token struct {
	Term       string // normalized form that is indexed and matched
	Start, End int    // byte range in the original text
}

// A Tokenizer splits text into tokens, in order, calling emit for each.
// The same tokenizer must be used to index and to search, since query
// words go through it too.
type Tokenizer func(text string, emit func(Token))

// DefaultTokenizer splits text into runs of letters, digits and marks, so
// punctuation, symbols and spaces separate words ("don't" is "don" "t",
// "snake_case" is "snake" "case"). Han, Hiragana, Katakana and Hangul
// syllables become one token per character, so text without spaces is
// searched by phrase. Terms are lower-cased with full case folding of ß
// and final sigma, compatibility-normalized (NFKC: "ﬁ" is "fi", full-width
// letters are ASCII), and stripped of diacritics on Latin, Greek and
// Cyrillic letters ("Café" is "cafe").
func DefaultTokenizer(text string, emit func(Token)) {
	tokenize(text, emit, true)
}

// AccentTokenizer is DefaultTokenizer without diacritic folding: "café"
// and "cafe" are different terms.
func AccentTokenizer(text string, emit func(Token)) {
	tokenize(text, emit, false)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Nd, r) ||
		unicode.Is(unicode.No, r) || unicode.Is(unicode.Nl, r) || unicode.IsMark(r) || unicode.Is(unicode.Co, r)
}

// isSingleton reports scripts written without spaces, indexed one
// character at a time.
func isSingleton(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || (r >= 0xAC00 && r <= 0xD7A3)
}

func tokenize(text string, emit func(Token), fold bool) {
	i := 0
	for i < len(text) {
		r, n := utf8.DecodeRuneInString(text[i:])
		if !isWordRune(r) || unicode.IsMark(r) {
			i += n
			continue
		}
		start := i
		if isSingleton(r) {
			i += n
			// Keep following combining marks with the character.
			for i < len(text) {
				m, k := utf8.DecodeRuneInString(text[i:])
				if !unicode.IsMark(m) {
					break
				}
				i += k
			}
		} else {
			for i < len(text) {
				m, k := utf8.DecodeRuneInString(text[i:])
				if !isWordRune(m) || isSingleton(m) {
					break
				}
				i += k
			}
		}
		if t := normalizeTerm(text[start:i], fold); t != "" {
			emit(Token{Term: t, Start: start, End: i})
		}
	}
}

// normalizeTerm folds case, compatibility forms and (if fold is set)
// diacritics.
func normalizeTerm(s string, fold bool) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		for i := 0; i < len(s); i++ {
			if c := s[i]; c >= 'A' && c <= 'Z' {
				b := []byte(s)
				for j := i; j < len(b); j++ {
					if c := b[j]; c >= 'A' && c <= 'Z' {
						b[j] = c + 32
					}
				}
				return string(b)
			}
		}
		return s
	}
	d := norm.NFKD.String(s)
	out := make([]byte, 0, len(d))
	var base rune
	for _, r := range d {
		if unicode.IsMark(r) {
			if fold && (unicode.Is(unicode.Latin, base) || unicode.Is(unicode.Greek, base) || unicode.Is(unicode.Cyrillic, base)) {
				continue
			}
			out = utf8.AppendRune(out, r)
			continue
		}
		base = r
		switch r {
		case 'ß', 'ẞ':
			out = append(out, "ss"...)
			continue
		case 'ς':
			r = 'σ'
		case 'ſ':
			r = 's'
		}
		if !isWordRune(r) {
			// NFKD can produce punctuation ("⑴" is "(1)"): drop it.
			continue
		}
		out = utf8.AppendRune(out, unicode.ToLower(r))
	}
	return norm.NFC.String(string(out))
}
