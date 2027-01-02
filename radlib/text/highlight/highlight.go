package highlight

import (
	"html"
	"io"
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// Tokenize tokenizes a whole text and returns the tokens of each line.
// Lines are split at "\n", and a "\r" before it is not part of the line.
// A line longer than DefaultMaxLineLength bytes is one plain token, as
// TokenizeLine describes.
func (g *Grammar) Tokenize(text string) [][]Token {
	var out [][]Token
	var st *State
	for _, line := range strings.Split(text, "\n") {
		var toks []Token
		toks, st = g.TokenizeLine(strings.TrimSuffix(line, "\r"), st)
		out = append(out, toks)
	}
	return out
}

// A Span is a run of a line in one style.
type Span struct {
	Start, End int // byte offsets into the line
	Style      Style
}

// Spans styles a line's tokens, joining neighbours that look the same.
func (th *Theme) Spans(toks []Token) []Span {
	var out []Span
	for _, t := range toks {
		s := th.Style(t.Scopes)
		if n := len(out); n > 0 && out[n-1].Style == s && out[n-1].End == t.Start {
			out[n-1].End = t.End
			continue
		}
		out = append(out, Span{t.Start, t.End, s})
	}
	return out
}

// WriteHTML writes text highlighted with g and th as an HTML <pre> element
// with inline styles, ready to embed in a page or an e-mail. A line
// longer than DefaultMaxLineLength bytes is written in one style, as
// TokenizeLine describes.
func WriteHTML(w io.Writer, g *Grammar, th *Theme, text string) error {
	var b strings.Builder
	def := th.Default()
	b.WriteString(`<pre style="background-color:`)
	b.WriteString(Hex(def.Background))
	b.WriteString(";color:")
	b.WriteString(Hex(def.Foreground))
	b.WriteString(`"><code>`)
	var st *State
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		line = strings.TrimSuffix(line, "\r")
		var toks []Token
		toks, st = g.TokenizeLine(line, st)
		for _, sp := range th.Spans(toks) {
			seg := html.EscapeString(line[sp.Start:sp.End])
			css := styleCSS(sp.Style, def)
			if css == "" {
				b.WriteString(seg)
				continue
			}
			b.WriteString(`<span style="`)
			b.WriteString(css)
			b.WriteString(`">`)
			b.WriteString(seg)
			b.WriteString("</span>")
		}
	}
	b.WriteString("</code></pre>\n")
	_, err := io.WriteString(w, b.String())
	return err
}

func styleCSS(s, def Style) string {
	var parts []string
	if s.Foreground != def.Foreground {
		parts = append(parts, "color:"+Hex(s.Foreground))
	}
	if s.Background != def.Background {
		parts = append(parts, "background-color:"+Hex(s.Background))
	}
	if s.FontStyle&Italic != 0 {
		parts = append(parts, "font-style:italic")
	}
	if s.FontStyle&Bold != 0 {
		parts = append(parts, "font-weight:bold")
	}
	switch {
	case s.FontStyle&Underline != 0 && s.FontStyle&Strikethrough != 0:
		parts = append(parts, "text-decoration:underline line-through")
	case s.FontStyle&Underline != 0:
		parts = append(parts, "text-decoration:underline")
	case s.FontStyle&Strikethrough != 0:
		parts = append(parts, "text-decoration:line-through")
	}
	return strings.Join(parts, ";")
}

// DefaultMaxLineLength is the line length, in bytes, past which
// TokenizeLine, Tokenize, WriteHTML and a Highlighter do not tokenize a
// line, as VS Code does: very long lines (minified code) get one token
// with the scopes open at their start. Tokenizing costs time quadratic
// in the length of a line for many grammars (see the package doc,
// "Limits"); only Highlighter.MaxLineLength changes the limit.
const DefaultMaxLineLength = 20000

// DefaultMaxLineSteps is the work, in text/regex steps (see
// regex.Regexp.BacktrackLimit), that the regular expression searches of
// one line may take together in TokenizeLine, Tokenize, WriteHTML and a
// Highlighter. Past it the rest of the line is one token with the scopes
// open at that point, and the state carries over unchanged (see
// Grammar.TokenizeLine). It is about 0.5 to 1.5 s of tokenizing, twice
// regex.DefaultSearchLimit; without it a 20 KB CSS line of "/*" took
// 2.5 s, as a rule's lookahead read to the end of the line for every
// token. The most any line of 2 million lines of Go, Markdown, YAML,
// JavaScript, CSS, HTML and other source took was 9.2 million steps, for
// a 5 KB line of a Go table of numbers; such a line takes about 18
// million steps at any length up to DefaultMaxLineLength, as each of the
// Go grammar's assignment lookaheads stops at its own search limit. Only
// a Highlighter with a negative MaxLineLength turns it off.
const DefaultMaxLineSteps = 1 << 25

// A Highlighter keeps the tokens of a text/buffer Buffer up to date as it
// is edited. It tokenizes lazily, only as far as the lines asked for, and
// after an edit it re-tokenizes from the edited line only until the
// tokenizer state matches what it was before, so typing in a large file
// costs a line or two.
//
// A Highlighter watches its buffer and must be used from the buffer's
// goroutine.
type Highlighter struct {
	// MaxLineLength is the line length, in bytes, past which a line is
	// not tokenized. Zero means DefaultMaxLineLength. A negative value
	// means no limit, for trusted text only: one long line, such as
	// minified code, can then take seconds or more to tokenize on the
	// buffer's goroutine. A negative value also turns off the
	// DefaultMaxLineSteps budget of each line.
	MaxLineLength int

	g       *Grammar
	buf     *buffer.Buffer
	count   int      // the buffer's lines
	lines   []hlLine // the first lines: as far as it has got once
	validTo int      // lines before this are tokenized from current states
	// toks are the tokens of some lines before validTo. Those of others are
	// made again when they are asked for, from the state before the line.
	toks   map[int][]Token
	cancel func()
	work   int // lines tokenized to get further, for tests
}

// keptTokens is how many lines a Highlighter keeps the tokens of. They take
// some hundred bytes a line, and a log can have millions of lines.
const keptTokens = 4096

// An hlLine is one line of the table. The table keeps this true: a line
// that is ok was tokenized from its current text and from a state equal
// to the end stored for the line before it. That stored end may itself
// be out of date (its line is then not ok, or is at or after validTo
// behind a line that is not ok); it is kept so that, when its line is
// tokenized again, the new end can be compared with the one the next
// line was tokenized from.
type hlLine struct {
	end *State
	ok  bool
}

// NewHighlighter returns a highlighter for buf using grammar g.
func NewHighlighter(g *Grammar, buf *buffer.Buffer) *Highlighter {
	h := &Highlighter{g: g, buf: buf, count: buf.LineCount(), toks: map[int][]Token{}}
	h.cancel = buf.Watch(h.changed)
	return h
}

// Close stops the highlighter from watching its buffer.
func (h *Highlighter) Close() {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
}

func (h *Highlighter) changed(c buffer.Change) {
	l := c.Line
	h.count += c.InsertedLines - c.RemovedLines
	h.moveTokens(l, c)
	h.validTo = min(h.validTo, l)
	// Drop the removed lines after l, add the inserted ones, and mark l
	// and the new lines for re-tokenizing.
	end := l + 1 + c.RemovedLines
	if end >= len(h.lines) {
		// Nothing is known of the lines after the edit.
		if l < len(h.lines) {
			clear(h.lines[l:])
			h.lines = h.lines[:l]
		}
		return
	}
	// The line after the edit was tokenized from the end state of the
	// last line the edit touched. The last new line keeps that state, so
	// that advanceTo can tell whether the lines after it still hold.
	carry := h.lines[end-1].end
	// Edit the table in place: copying all of it for every keystroke
	// costs megabytes in a large file.
	fresh := c.InsertedLines + 1
	if fresh == end-l {
		clear(h.lines[l:end])
	} else {
		h.lines = slices.Replace(h.lines, l, end, make([]hlLine, fresh)...)
	}
	h.lines[l+fresh-1].end = carry
}

// moveTokens drops the kept tokens of the lines that c changed, from line l
// on, and moves those of the lines after it.
func (h *Highlighter) moveTokens(l int, c buffer.Change) {
	if c.InsertedLines == c.RemovedLines {
		if c.RemovedLines < len(h.toks) {
			for i := l; i <= l+c.RemovedLines; i++ {
				delete(h.toks, i)
			}
			return
		}
	}
	toks := make(map[int][]Token, len(h.toks))
	for i, t := range h.toks {
		switch {
		case i < l:
			toks[i] = t
		case i > l+c.RemovedLines:
			toks[i+c.InsertedLines-c.RemovedLines] = t
		}
	}
	h.toks = toks
}

// Line returns the tokens of line i, tokenizing up to it if needed.
func (h *Highlighter) Line(i int) []Token {
	if i < 0 || i >= h.count {
		return nil
	}
	h.advanceTo(i + 1)
	toks, ok := h.toks[i]
	if !ok {
		toks, _ = h.tokenize(i)
		h.keep(i, toks)
	}
	return toks
}

// State returns the tokenizer state at the end of line i.
func (h *Highlighter) State(i int) *State {
	if i < 0 || i >= h.count {
		return nil
	}
	h.advanceTo(i + 1)
	return h.lines[i].end
}

// Advance tokenizes up to n more lines ahead of what has been asked for,
// for idle-time work, and reports whether every line is now up to date.
func (h *Highlighter) Advance(n int) bool {
	h.advanceTo(min(h.validTo+n, h.count))
	return h.validTo >= h.count
}

// ValidLines returns how many leading lines are up to date.
func (h *Highlighter) ValidLines() int { return h.validTo }

// keep keeps the tokens of line i.
func (h *Highlighter) keep(i int, toks []Token) {
	if len(h.toks) >= keptTokens {
		clear(h.toks)
	}
	h.toks[i] = toks
}

// tokenize tokenizes line i from the end stored for the line before it.
func (h *Highlighter) tokenize(i int) ([]Token, *State) {
	maxLen, maxSteps := h.MaxLineLength, DefaultMaxLineSteps
	switch {
	case maxLen == 0:
		maxLen = DefaultMaxLineLength
	case maxLen < 0:
		maxLen, maxSteps = math.MaxInt, 0 // no limits
	}
	var prev *State
	if i > 0 {
		prev = h.lines[i-1].end
	}
	line := string(h.buf.Line(i))
	if len(line) > maxLen {
		return h.g.plainLine(line, prev), prev
	}
	toks, end := h.g.tokenizeLine(line, prev, maxSteps)
	if end.Equal(prev) {
		end = prev // one state for a run of lines takes less memory
	}
	return toks, end
}

func (h *Highlighter) advanceTo(n int) {
	for h.validTo < n {
		i := h.validTo
		toks, end := h.tokenize(i)
		h.keep(i, toks)
		h.work++
		if i == len(h.lines) {
			h.lines = append(h.lines, hlLine{})
		}
		old := h.lines[i]
		h.lines[i] = hlLine{end: end, ok: true}
		h.validTo = i + 1
		if h.validTo == len(h.lines) {
			continue
		}
		if old.end.Equal(end) {
			// The following cached lines were computed from this same
			// state: they are still right up to the next line that changed.
			for h.validTo < len(h.lines) && h.lines[h.validTo].ok {
				h.validTo++
			}
		} else {
			// The next line was tokenized from another state. Say so now:
			// tokenizing may stop here, and a later edit above must not
			// skip over that line. Its own end stays for the same check.
			h.lines[h.validTo].ok = false
		}
	}
}
