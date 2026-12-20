package lineedit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// buffer is the text being edited and the cursor, a byte offset that is
// always on a grapheme cluster boundary.
type buffer struct {
	text string
	pos  int
}

// prevCluster returns the start of the cluster before pos.
func (b *buffer) prevCluster(pos int) int {
	// Walk from the start of the line: clusters cannot be found backwards
	// reliably.
	start := strings.LastIndexByte(b.text[:pos], '\n') + 1
	if start == pos {
		return max(pos-1, 0) // over a line break
	}
	p := start
	for p < pos {
		n := segment.FirstGrapheme(b.text[p:])
		if p+n >= pos {
			return p
		}
		p += n
	}
	return p
}

// nextCluster returns the end of the cluster at pos.
func (b *buffer) nextCluster(pos int) int {
	if pos >= len(b.text) {
		return len(b.text)
	}
	if b.text[pos] == '\n' {
		return pos + 1
	}
	n := segment.FirstGrapheme(b.text[pos:])
	// A cluster never runs over a line break here.
	if i := strings.IndexByte(b.text[pos:pos+n], '\n'); i > 0 {
		n = i
	}
	return pos + n
}

func (b *buffer) lineStart(pos int) int { return strings.LastIndexByte(b.text[:pos], '\n') + 1 }

func (b *buffer) lineEnd(pos int) int {
	if i := strings.IndexByte(b.text[pos:], '\n'); i >= 0 {
		return pos + i
	}
	return len(b.text)
}

// words returns the UAX 29 word segments of the text with their starts.
func (b *buffer) wordStarts() (starts []int, wordLike []bool) {
	p := 0
	for w := range segment.Words(b.text) {
		starts = append(starts, p)
		wordLike = append(wordLike, segment.IsWordLike(w))
		p += len(w)
	}
	return starts, wordLike
}

// nextWordEnd returns the end of the next word after pos (Alt+F).
func (b *buffer) nextWordEnd(pos int) int {
	starts, like := b.wordStarts()
	for i := range starts {
		end := len(b.text)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if like[i] && end > pos {
			return end
		}
	}
	return len(b.text)
}

// prevWordStart returns the start of the word before pos (Alt+B).
func (b *buffer) prevWordStart(pos int) int {
	starts, like := b.wordStarts()
	for i := len(starts) - 1; i >= 0; i-- {
		if like[i] && starts[i] < pos {
			return starts[i]
		}
	}
	return 0
}

// prevSpaceWord returns where Ctrl+W kills back to: over spaces, then
// over non-spaces, as bash's unix-word-rubout does.
func (b *buffer) prevSpaceWord(pos int) int {
	p := pos
	for p > 0 {
		r, n := utf8.DecodeLastRuneInString(b.text[:p])
		if !unicode.IsSpace(r) {
			break
		}
		p -= n
	}
	for p > 0 {
		r, n := utf8.DecodeLastRuneInString(b.text[:p])
		if unicode.IsSpace(r) {
			break
		}
		p -= n
	}
	return p
}

// replace replaces text[a:c] with s and puts the cursor after s.
func (b *buffer) replace(a, c int, s string) {
	b.text = b.text[:a] + s + b.text[c:]
	b.pos = a + len(s)
}

// clean makes typed or pasted text safe to keep: CR LF and CR become LF,
// tabs become spaces, and other control characters are dropped.
func clean(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\r' || r == '\n':
			return '\n'
		case r == '\t':
			return ' '
		case r < 0x20, r == 0x7f, r >= 0x80 && r < 0xa0:
			return -1
		}
		return r
	}, s)
}
