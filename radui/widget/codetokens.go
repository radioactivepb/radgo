package widget

import (
	"slices"
	"sort"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

const (
	// codeTokenLine is the longest line, in bytes, whose tokens show: as
	// in text/highlight, a longer one is data, and each edit in it would
	// style all of it again.
	codeTokenLine = 20000
	// codeTokenGrow is how much of the text inserted next to a token is
	// looked at for the rest of its word.
	codeTokenGrow = 256
)

// CodeToken is a piece of a CodeEditor's text that another program, such
// as a language server, knows the meaning of (SetTokens).
//
// Experimental: new in 0.4.
type CodeToken struct {
	// Start and End are byte offsets: the range [Start, End).
	Start, End int
	// Kind is any number; SetTokens' style function turns it into a
	// look.
	Kind int
}

// codeTokens holds a CodeEditor's tokens. They follow edits without
// moving every one of them for every keystroke: those from gap on are
// shift bytes further on than they say, and an edit moves the gap to
// where it is.
type codeTokens struct {
	toks       []CodeToken // in order, not overlapping; an edit may leave empty ones
	gap, shift int
	style      func(kind int) TextStyle
}

// SetTokens colours tokens, over the styler's colours and under every
// decoration (SetDecorations) and a FindBar's matches; none removes them.
// It is for semantic highlighting: a language server's knowledge of what
// each name is, which comes later than the styler's colours and for the
// whole text at once.
//
// style gives a kind's look; a zero field keeps what the styler gave. It
// is called when a line is laid out, so it should be quick and always
// give the same look for a kind until Restyle, which a program calls when
// its colours change. Start and End of the style are ignored, and Bold
// and Italic do nothing in the monospace text.
//
// tokens must be in order of their Start and not overlap: what overlaps
// the token before is left out. Tokens past the 100 000th are dropped,
// and none show in a line of more than 20 000 bytes. The slice is not
// kept. Only the lines that look different are laid out again, so tokens
// can be replaced often.
//
// Until the next SetTokens the tokens follow edits, so that colours do
// not flicker while the user types: a word typed on at either end stays
// one token, and other text inserted next to a token stays out of it. A
// line break ends a token it is inserted into. SetText removes the
// tokens.
//
// Experimental: new in 0.4.
func (c *CodeEditor) SetTokens(tokens []CodeToken, style func(kind int) TextStyle) {
	c.flush()
	old := c.tokens
	c.tokens = nil
	if len(tokens) > 0 && style != nil {
		s := &codeTokens{style: style, toks: make([]CodeToken, 0, min(len(tokens), codeMarkLimit))}
		at, n := 0, c.buf.Len()
		for _, t := range tokens {
			t.Start, t.End = max(t.Start, at), min(t.End, n)
			if t.Start >= t.End {
				continue
			}
			if len(s.toks) == codeMarkLimit {
				break
			}
			s.toks = append(s.toks, t)
			at = t.End
		}
		s.gap = len(s.toks)
		c.tokens = s
	}
	for ln := range c.rows {
		src, ls := c.lineText(ln), c.buf.LineStart(ln)
		if !slices.Equal(old.styles(ls, src), c.tokens.styles(ls, src)) {
			c.restyleRow(ln)
		}
	}
	c.Invalidate()
}

// Tokens returns the tokens of SetTokens where they are now, moved by the
// edits since, in order. Tokens whose text was deleted are left out.
//
// Experimental: new in 0.4.
func (c *CodeEditor) Tokens() []CodeToken {
	if c.tokens == nil {
		return nil
	}
	var out []CodeToken
	for i := range c.tokens.toks {
		if t := c.tokens.at(i); t.Start < t.End {
			out = append(out, t)
		}
	}
	return out
}

// at returns token i where it is now.
func (s *codeTokens) at(i int) CodeToken {
	t := s.toks[i]
	if i >= s.gap {
		t.Start += s.shift
		t.End += s.shift
	}
	return t
}

// styles returns the looks of the tokens in the line src, which starts at
// ls.
func (s *codeTokens) styles(ls int, src string) []TextStyle {
	if s == nil || len(src) > codeTokenLine {
		return nil
	}
	var out []TextStyle
	at := 0
	for i := sort.Search(len(s.toks), func(i int) bool { return s.at(i).End > ls }); i < len(s.toks); i++ {
		t := s.at(i)
		if t.Start >= ls+len(src) {
			break
		}
		a, b := max(at, codeRuneStart(src, t.Start-ls)), codeRuneStart(src, t.End-ls)
		if a >= b {
			continue
		}
		at = b
		st := s.style(t.Kind)
		st.Start, st.End = a, b
		if st != (TextStyle{Start: a, End: b}) {
			out = append(out, st)
		}
	}
	return out
}

// codeRuneStart clamps i to s and moves it back to the start of the
// character holding it.
func codeRuneStart(s string, i int) int {
	i = max(0, min(i, len(s)))
	for k := 1; k < utf8.UTFMax && i > 0 && i < len(s) && !utf8.RuneStart(s[i]); k++ {
		i--
	}
	return i
}

// change moves the tokens through a change to the buffer, whose text is
// already the one after it (and after the later changes of the same edit
// call: then a token may grow by the wrong characters, until the next
// SetTokens).
func (s *codeTokens) change(b *buffer.Buffer, ch buffer.Change) {
	if s == nil {
		return
	}
	first := sort.Search(len(s.toks), func(i int) bool { return s.at(i).End >= ch.Off })
	for ; s.gap > first; s.gap-- {
		s.toks[s.gap-1].Start -= s.shift
		s.toks[s.gap-1].End -= s.shift
	}
	for ; s.gap < first; s.gap++ {
		s.toks[s.gap] = s.at(s.gap)
	}
	// Now the tokens the change touches, each to where it ends up.
	oldEnd, newEnd, delta := ch.Off+ch.Removed, ch.Off+ch.Inserted, ch.Inserted-ch.Removed
	low := 0 // the end of the token before
	for ; s.gap < len(s.toks); s.gap++ {
		t := s.at(s.gap)
		if t.Start > oldEnd {
			break
		}
		switch {
		case t.Start == t.End:
			t.Start = max(low, min(t.Start, ch.Off))
			t.End = t.Start
		case t.Start >= ch.Off && t.End <= oldEnd: // deleted
			t.Start = max(low, ch.Off)
			t.End = t.Start
		case t.End <= oldEnd: // its end changed, or text came after it
			t.End = ch.Off + codeWordAfter(b, ch.Off, ch.Inserted)
		case t.Start >= ch.Off: // its start changed, or text came before it
			t.Start = max(low, newEnd-codeWordBefore(b, newEnd, ch.Inserted))
			t.End += delta
		default: // inside it
			t.End += delta
			if ch.InsertedLines > 0 && ch.Off <= b.Len() {
				t.End = min(t.End, max(ch.Off, b.LineEnd(b.LineOf(ch.Off))))
			}
		}
		low = t.End
		s.toks[s.gap] = t
	}
	s.shift += delta
}

// codeWordAfter returns how many of the n bytes inserted at off go on the
// word that ends there.
func codeWordAfter(b *buffer.Buffer, off, n int) int {
	n = min(n, codeTokenGrow, b.Len()-off)
	if n <= 0 || off == 0 || !codeWordByte(b.ByteAt(off-1)) {
		return 0
	}
	for i, x := range b.Slice(off, off+n) {
		if !codeWordByte(x) {
			return i
		}
	}
	return n
}

// codeWordBefore returns how many of the n bytes inserted before off
// belong to the word that starts there.
func codeWordBefore(b *buffer.Buffer, off, n int) int {
	n = min(n, codeTokenGrow, off)
	if n <= 0 || off >= b.Len() || !codeWordByte(b.ByteAt(off)) {
		return 0
	}
	x := b.Slice(off-n, off)
	for i := range x {
		if !codeWordByte(x[len(x)-1-i]) {
			return i
		}
	}
	return n
}

// codeWordByte reports whether x is part of a word: an ASCII letter or
// digit, an underscore, or part of any other character.
func codeWordByte(x byte) bool {
	return x == '_' || x >= utf8.RuneSelf || '0' <= x && x <= '9' || 'a' <= x|0x20 && x|0x20 <= 'z'
}
