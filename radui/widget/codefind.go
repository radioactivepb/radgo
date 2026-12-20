package widget

import (
	"bytes"
	"regexp"

	"git.radon.win/radon/radlib-go/v2/text/buffer"
)

// Search in a CodeEditor (radui-go issue #115): Find and ReplaceAll
// read the text where the buffer keeps it, a line at a time, so a find
// bar can search a 10 MB file on every keystroke without copying it.

// codeFindBack is how far back Find steps at a time when searching
// backward, in bytes.
const codeFindBack = 64 << 10

// codeLines calls f with each line of bytes [from, to) of snap, where
// from is a line start and to a line's end (Snapshot.LineEnd, or the
// text's end), without its line break, and with the offset where it
// starts, until f returns false. A line that lies within one of the
// buffer's pieces is passed as it is kept; one split across pieces is
// copied into a scratch buffer. f must not keep line.
func codeLines(snap buffer.Snapshot, from, to int, f func(ls int, line []byte) bool) {
	var part []byte // the start of a line split across pieces
	ls := from
	for ch := range snap.Chunks(from, to) {
		for len(ch) > 0 {
			i := indexNL(ch)
			if i < 0 {
				part = append(part, ch...)
				break
			}
			line := ch[:i]
			if len(part) > 0 {
				part = append(part, line...)
				line = part
			}
			if !f(ls, trimCR(line)) {
				return
			}
			ls += len(line) + 1
			part = part[:0]
			ch = ch[i+1:]
		}
	}
	f(ls, part) // the last line, which to ends
}

func indexNL(b []byte) int {
	for i, c := range b {
		if c == '\n' {
			return i
		}
	}
	return -1
}

// trimCR drops the "\r" of a "\r\n" line break, which the buffer counts
// as part of the break (LineEnd stops before it).
func trimCR(line []byte) []byte {
	if n := len(line); n > 0 && line[n-1] == '\r' {
		return line[:n-1]
	}
	return line
}

// codeMayMatch reports whether re matches in line. For a pattern that
// is a plain string it looks for the string, several times quicker
// than the regexp machinery on lines that do not hold it.
func codeMayMatch(re *regexp.Regexp, line []byte) bool {
	if lit, whole := re.LiteralPrefix(); whole {
		return lit != "" && bytes.Contains(line, []byte(lit))
	}
	return re.Match(line)
}

// lineMatches returns the non-empty matches of re in line, as
// MatchStyler marks them.
func lineMatches(re *regexp.Regexp, line []byte) [][]int {
	if !codeMayMatch(re, line) {
		return nil
	}
	all := re.FindAllIndex(line, -1)
	out := all[:0]
	for _, m := range all {
		if m[0] < m[1] {
			out = append(out, m)
		}
	}
	return out
}

// Find returns the next match of re: forward, the first that starts at
// or after byte offset from; with backward, the last that starts before
// from. Matches are found a line at a time, as MatchStyler marks them,
// so a match does not span lines and an empty match does not count. ok
// is false when there is none that way, or re is nil; to wrap around,
// search again from 0 or from the end.
//
// It reads the text where the buffer keeps it, a line at a time,
// without copying the whole text: searching a 10 MB file costs about
// what the pattern costs (tens of milliseconds for a word), so a find
// bar can search as the user types.
func (c *CodeEditor) Find(re *regexp.Regexp, from int, backward bool) (start, end int, ok bool) {
	if re == nil {
		return 0, 0, false
	}
	c.flush()
	snap := c.buf.Snapshot()
	from = c.clampOff(from)
	if !backward {
		first := snap.LineStart(snap.LineOf(from))
		codeLines(snap, first, snap.Len(), func(ls int, line []byte) bool {
			for _, m := range lineMatches(re, line) {
				if ls+m[0] >= from {
					start, end, ok = ls+m[0], ls+m[1], true
					return false
				}
			}
			return true
		})
		return start, end, ok
	}
	// Backward: search windows of whole lines forward, each ending
	// where the last began, keeping the last match before from.
	hi := snap.LineOf(from)
	for {
		lo := snap.LineOf(max(0, snap.LineStart(hi)-codeFindBack))
		codeLines(snap, snap.LineStart(lo), snap.LineEnd(hi), func(ls int, line []byte) bool {
			for _, m := range lineMatches(re, line) {
				if ls+m[0] < from {
					start, end, ok = ls+m[0], ls+m[1], true
				}
			}
			return true
		})
		if ok || lo == 0 {
			return start, end, ok
		}
		hi = lo - 1
	}
}

// ReplaceAll replaces every match of re, found as Find finds them, with
// repl, in which $1 or ${name} stand for the match's groups as in
// regexp.Regexp.Expand ($$ for a dollar sign). It is one undo step, as a
// program's edit: the caret and selection stay, moved by the changes
// before them. OnChange is called once if anything was replaced. It
// returns how many matches it replaced; with a nil re it replaces
// nothing and returns 0.
//
// Like Find, it reads the text a line at a time; only the replacements
// are copied. Its cost grows linearly with the number of matches, about
// 8 microseconds and 10 KB of short-lived allocation each, mostly the
// buffer applying the edits: 50,000 matches take about 0.4 s and
// 500,000 about 4.5 s, peaking near 450 MB (Linux amd64). A program
// that may replace that many should say so, or run it off a keystroke.
func (c *CodeEditor) ReplaceAll(re *regexp.Regexp, repl string) int {
	if re == nil {
		return 0
	}
	c.flush()
	snap := c.buf.Snapshot()
	var edits []buffer.Edit
	tmpl := []byte(repl)
	codeLines(snap, 0, snap.Len(), func(ls int, line []byte) bool {
		if !codeMayMatch(re, line) {
			return true
		}
		for _, m := range re.FindAllSubmatchIndex(line, -1) {
			if m[0] == m[1] {
				continue
			}
			edits = append(edits, buffer.Edit{Off: ls + m[0], Len: m[1] - m[0], Text: re.Expand(nil, tmpl, line, m)})
		}
		return true
	})
	if len(edits) == 0 {
		return 0
	}
	c.buf.Seal()
	if err := c.buf.Apply(edits); err != nil {
		return 0 // cannot happen: matches do not overlap
	}
	c.buf.Seal()
	c.edited()
	c.sync(false)
	return len(edits)
}
